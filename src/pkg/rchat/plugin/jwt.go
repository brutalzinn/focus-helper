package plugin

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/big"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	jwksMinRefetch         = 30 * time.Second
	backchannelLogoutEvent = "http://schemas.openid.net/event/backchannel-logout"
)

// jwksStore caches RChat's RSA public keys by kid.
type jwksStore struct {
	url  string
	http *http.Client

	mu   sync.Mutex
	keys map[string]*rsa.PublicKey
	last time.Time // last refresh; the first load does not count
}

func newJWKSStore(baseURL string, client *http.Client) *jwksStore {
	return &jwksStore{url: strings.TrimRight(baseURL, "/") + "/.well-known/jwks.json", http: client}
}

// get returns the cached keys, fetching them the first time.
func (s *jwksStore) get(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keys == nil {
		keys, err := s.fetch(ctx)
		if err != nil {
			return nil, err
		}
		s.keys = keys
	}
	return s.keys, nil
}

// refresh refetches the keys (key rotation), at most once per jwksMinRefetch.
func (s *jwksStore) refresh(ctx context.Context, now time.Time) (map[string]*rsa.PublicKey, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.keys != nil && !s.last.IsZero() && now.Sub(s.last) < jwksMinRefetch {
		return s.keys, nil
	}
	s.last = now
	keys, err := s.fetch(ctx)
	if err != nil {
		return nil, err
	}
	s.keys = keys
	return keys, nil
}

func (s *jwksStore) fetch(ctx context.Context) (map[string]*rsa.PublicKey, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", acceptJSON)
	resp, err := s.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: HTTP %d", s.url, resp.StatusCode)
	}
	var set struct {
		Keys []struct{ Kty, Kid, N, E string }
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxBodyBytes)).Decode(&set); err != nil {
		return nil, fmt.Errorf("GET %s: decode answer: %w", s.url, err)
	}
	keys := map[string]*rsa.PublicKey{}
	for _, k := range set.Keys {
		n, errN := base64.RawURLEncoding.DecodeString(k.N)
		e, errE := base64.RawURLEncoding.DecodeString(k.E)
		if k.Kty != "RSA" || errN != nil || errE != nil || len(n) == 0 || len(e) == 0 || len(e) > 4 {
			continue
		}
		keys[k.Kid] = &rsa.PublicKey{N: new(big.Int).SetBytes(n), E: int(new(big.Int).SetBytes(e).Int64())}
	}
	return keys, nil
}

// verify returns the claims of a valid RChat RS256 token, or nil. An unknown
// key or a failed signature refetches the keys once.
func (s *jwksStore) verify(ctx context.Context, token, clientID, tenant string, now time.Time) map[string]any {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	header, claims := decodeSegment(parts[0]), decodeSegment(parts[1])
	kid, ok := header["kid"].(string)
	if !ok || header["alg"] != "RS256" || claims == nil {
		return nil
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return nil
	}
	sum := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	signed := func(keys map[string]*rsa.PublicKey, err error) bool {
		if err != nil {
			log.Printf("[RChat] JWKS: %v", err)
			return false
		}
		key := keys[kid]
		return key != nil && rsa.VerifyPKCS1v15(key, crypto.SHA256, sum[:], sig) == nil
	}
	if !signed(s.get(ctx)) && !signed(s.refresh(ctx, now)) {
		return nil
	}
	exp, ok := claims["exp"].(float64)
	if !ok || exp <= float64(now.Unix()) || !hasAudience(claims["aud"], clientID) || claims["tenant"] != tenant {
		return nil
	}
	return claims
}

// verifyLogout is verify plus the OIDC back-channel logout token rules.
func (s *jwksStore) verifyLogout(ctx context.Context, token, clientID, tenant string, now time.Time) map[string]any {
	claims := s.verify(ctx, token, clientID, tenant, now)
	if claims == nil {
		return nil
	}
	head, _, _ := strings.Cut(token, ".")
	if decodeSegment(head)["typ"] != "logout+jwt" {
		return nil
	}
	if _, found := claims["nonce"]; found {
		return nil
	}
	events, _ := claims["events"].(map[string]any)
	if _, found := events[backchannelLogoutEvent]; !found {
		return nil
	}
	return claims
}

func decodeSegment(segment string) map[string]any {
	b, err := base64.RawURLEncoding.DecodeString(segment)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(b, &m) != nil {
		return nil
	}
	return m
}

func hasAudience(aud any, clientID string) bool {
	if list, ok := aud.([]any); ok {
		for _, a := range list {
			if a == clientID {
				return true
			}
		}
		return false
	}
	return aud == clientID
}

// verifyServiceToken checks the Bearer JWT RChat puts on plugin calls. It
// returns nil when the token is invalid or the plugin is not connected.
func (p *Plugin) verifyServiceToken(ctx context.Context, token string) map[string]any {
	store, tenant := p.verifier()
	if store == nil {
		return nil
	}
	return store.verify(ctx, token, p.cfg.ClientID, tenant, p.now())
}

// verifyLogoutToken checks a back-channel logout_token, like verifyServiceToken.
func (p *Plugin) verifyLogoutToken(ctx context.Context, token string) map[string]any {
	store, tenant := p.verifier()
	if store == nil {
		return nil
	}
	return store.verifyLogout(ctx, token, p.cfg.ClientID, tenant, p.now())
}

// verifier returns the key store and tenant (company host) of the connection.
func (p *Plugin) verifier() (*jwksStore, string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn == nil || p.jwks == nil {
		return nil, ""
	}
	u, err := url.Parse(p.conn.URL)
	if err != nil || u.Host == "" {
		return nil, ""
	}
	return p.jwks, u.Host
}
