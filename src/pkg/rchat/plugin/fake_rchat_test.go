package plugin

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeRChat implements just the RChat routes the plugin uses.
type fakeRChat struct {
	*httptest.Server
	key      *rsa.PrivateKey
	mu       sync.Mutex
	webhooks []map[string]any
	sent     []map[string]any
	revoked  []string
	jwksHits int
}

const (
	fakeClientID = "client-1"
	fakeSecret   = "secret-1"
	fakeCode     = "code-1"
	fakeAgentTok = "agent-token-1"
	fakeSigning  = "signing-key-1"
	fakeAgentID  = "agent-1"
)

func newFakeRChat(t *testing.T) *fakeRChat {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRChat{key: key}
	mux := http.NewServeMux()
	agent := func(r *http.Request) bool { return r.Header.Get("Authorization") == "Bearer "+fakeAgentTok }
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("code") != fakeCode || r.Form.Get("client_secret") != fakeSecret || r.Form.Get("grant_type") != "authorization_code" {
			writeJSON(w, 400, map[string]any{"error": "invalid_grant"})
			return
		}
		writeJSON(w, 200, map[string]any{"access_token": "user-token-1"})
	})
	mux.HandleFunc("GET /api/oauth/userinfo", func(w http.ResponseWriter, r *http.Request) {
		host := strings.TrimPrefix(f.URL, "https://")
		writeJSON(w, 200, map[string]any{"sub": "u-1", "company": map[string]any{"domain": host}})
	})
	mux.HandleFunc("POST /api/oauth/plugin/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer user-token-1" {
			writeJSON(w, 403, map[string]any{"code": "TENANT_FORBIDDEN"})
			return
		}
		writeJSON(w, 200, map[string]any{"url": f.URL, "token": fakeAgentTok})
	})
	mux.HandleFunc("GET /api/agent", func(w http.ResponseWriter, r *http.Request) {
		if !agent(r) {
			writeJSON(w, 401, nil)
			return
		}
		writeJSON(w, 200, map[string]any{"success": true,
			"data": map[string]any{"id": fakeAgentID, "name": "Focus Helper"},
			"links": map[string]any{
				"send_message": f.URL + "/api/custom/messages", "webhooks": f.URL + "/api/webhooks",
				"signing_key": f.URL + "/api/webhooks/signing-key", "revoke": f.URL + "/api/oauth/revoke",
			}})
	})
	mux.HandleFunc("GET /api/webhooks/signing-key", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{"signing_key": fakeSigning})
	})
	mux.HandleFunc("/api/webhooks", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Method == http.MethodPost {
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			f.webhooks = append(f.webhooks, body)
			writeJSON(w, 201, body)
			return
		}
		writeJSON(w, 200, f.webhooks)
	})
	mux.HandleFunc("POST /api/custom/messages", func(w http.ResponseWriter, r *http.Request) {
		if !agent(r) {
			writeJSON(w, 401, nil)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.sent = append(f.sent, body)
		f.mu.Unlock()
		writeJSON(w, 201, map[string]any{"success": true, "data": map[string]any{"conversation_id": "conv-1", "message_id": "m-1"}})
	})
	mux.HandleFunc("POST /api/oauth/revoke", func(w http.ResponseWriter, r *http.Request) {
		id, secret, _ := r.BasicAuth()
		_ = r.ParseForm()
		if id != fakeClientID || secret != fakeSecret {
			w.WriteHeader(401)
			return
		}
		f.mu.Lock()
		f.revoked = append(f.revoked, r.Form.Get("token"))
		f.mu.Unlock()
		w.WriteHeader(200)
	})
	mux.HandleFunc("GET /.well-known/jwks.json", func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.jwksHits++
		f.mu.Unlock()
		writeJSON(w, 200, map[string]any{"keys": []map[string]any{{
			"kty": "RSA", "kid": "rchat-oauth", "alg": "RS256", "use": "sig",
			"n": base64.RawURLEncoding.EncodeToString(f.key.N.Bytes()),
			"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(f.key.E)).Bytes()),
		}}})
	})
	f.Server = httptest.NewTLSServer(mux)
	t.Cleanup(f.Close)
	return f
}

func (f *fakeRChat) host() string { u, _ := url.Parse(f.URL); return u.Host }

// jwt signs claims as RChat does (RS256, kid rchat-oauth); typ is "JWT" or "logout+jwt".
func (f *fakeRChat) jwt(t *testing.T, typ string, claims map[string]any) string {
	t.Helper()
	return f.signJWT(t, map[string]any{"alg": "RS256", "kid": "rchat-oauth", "typ": typ}, claims)
}

// signJWT signs with RChat's key under any header, to forge odd alg/kid values.
func (f *fakeRChat) signJWT(t *testing.T, header, claims map[string]any) string {
	t.Helper()
	enc := func(v any) string { b, _ := json.Marshal(v); return base64.RawURLEncoding.EncodeToString(b) }
	head := enc(header)
	body := enc(claims)
	sum := sha256.Sum256([]byte(head + "." + body))
	sig, err := rsa.SignPKCS1v15(rand.Reader, f.key, crypto.SHA256, sum[:])
	if err != nil {
		t.Fatal(err)
	}
	return head + "." + body + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func (f *fakeRChat) serviceClaims() map[string]any {
	return map[string]any{"iss": f.URL, "aud": fakeClientID, "sub": fakeAgentID, "tenant": f.host(),
		"iat": time.Now().Unix(), "exp": time.Now().Add(5 * time.Minute).Unix(), "jti": "j-1"}
}
