package plugin

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func logoutRequest(token string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/api/auth/backchannel-logout",
		strings.NewReader(url.Values{"logout_token": {token}}.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func disconnectRequest(remoteAddr string) *http.Request {
	r := httptest.NewRequest(http.MethodPost, "/disconnect", nil)
	r.RemoteAddr = remoteAddr
	return r
}

func TestBackchannelLogoutClearsConnectionAndIsIdempotent(t *testing.T) {
	fake := newFakeRChat(t)
	p := newConnectedPlugin(t, fake)
	tok := fake.jwt(t, "logout+jwt", fake.logoutClaims())
	for try := 1; try <= 2; try++ {
		w := serve(p, logoutRequest(tok))
		if w.Code != http.StatusOK || w.Header().Get("Cache-Control") != "no-store" {
			t.Errorf("try %d: status = %d Cache-Control = %q, want 200 no-store", try, w.Code, w.Header().Get("Cache-Control"))
		}
		assertDisconnected(t, p)
	}
}

func TestBackchannelLogoutRejectsInvalidToken(t *testing.T) {
	fake := newFakeRChat(t)
	p := newConnectedPlugin(t, fake)
	for name, tok := range map[string]string{
		"wrong aud": fake.jwt(t, "logout+jwt", with(fake.logoutClaims(), "aud", "client-2")),
		"no token":  "",
	} {
		if w := serve(p, logoutRequest(tok)); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want 400", name, w.Code)
		}
	}
	if p.Connected() == nil {
		t.Error("an invalid logout token disconnected the plugin")
	}
}

func TestDisconnectRefusesProxiedOrRemoteClients(t *testing.T) {
	p := newConnectedPlugin(t, newFakeRChat(t))
	forwarded := disconnectRequest("127.0.0.1:1234")
	forwarded.Header.Set("X-Forwarded-For", "1.2.3.4")
	realIP := disconnectRequest("127.0.0.1:1234")
	realIP.Header.Set("X-Real-IP", "1.2.3.4")
	for name, r := range map[string]*http.Request{
		"X-Forwarded-For": forwarded,
		"X-Real-IP":       realIP,
		"remote address":  disconnectRequest("10.0.0.5:1234"),
	} {
		if w := serve(p, r); w.Code != http.StatusForbidden {
			t.Errorf("%s: status = %d, want 403", name, w.Code)
		}
	}
	if p.Connected() == nil {
		t.Error("a refused /disconnect disconnected the plugin")
	}
}

func TestDisconnectRevokesAndClears(t *testing.T) {
	fake := newFakeRChat(t)
	p := newConnectedPlugin(t, fake)
	if w := serve(p, disconnectRequest("127.0.0.1:1234")); w.Code != http.StatusOK || w.Body.String() != "disconnected" {
		t.Errorf("answer = %d %q, want 200 disconnected", w.Code, w.Body.String())
	}
	fake.mu.Lock()
	revoked := append([]string(nil), fake.revoked...)
	fake.mu.Unlock()
	if !reflect.DeepEqual(revoked, []string{fakeAgentTok}) {
		t.Errorf("revoked = %v, want [%s]", revoked, fakeAgentTok)
	}
	assertDisconnected(t, p)
}

func TestDisconnectClearsEvenWhenRevokeFails(t *testing.T) {
	fake := newFakeRChat(t)
	p := newConnectedPlugin(t, fake)
	fake.Close()
	if w := serve(p, disconnectRequest("[::1]:1234")); w.Code != http.StatusOK || w.Body.String() != "disconnected" {
		t.Errorf("answer = %d %q, want 200 disconnected", w.Code, w.Body.String())
	}
	assertDisconnected(t, p)
}

func TestServeStopsWithContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- New(Config{}, nil).Serve(ctx, "127.0.0.1:0") }()
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Serve = %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not stop")
	}
}

func TestFromEnv(t *testing.T) {
	t.Setenv("FOCUSHELPER_RCHAT_DOMAIN", "rchat.test")
	t.Setenv("FOCUSHELPER_RCHAT_OAUTH_CLIENT_ID", "")
	t.Setenv("FOCUSHELPER_RCHAT_OAUTH_CLIENT_SECRET", fakeSecret)
	t.Setenv("FOCUSHELPER_RCHAT_OAUTH_REDIRECT_URI", "https://fh.test/oauth/callback")
	t.Setenv("FOCUSHELPER_RCHAT_WEBHOOK_URL", "https://fh.test/webhook")
	if _, ok := FromEnv(); ok {
		t.Error("ok = true without a client id")
	}

	t.Setenv("FOCUSHELPER_RCHAT_OAUTH_CLIENT_ID", fakeClientID)
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	want := Config{
		Domain:       "rchat.test",
		ClientID:     fakeClientID,
		ClientSecret: fakeSecret,
		RedirectURI:  "https://fh.test/oauth/callback",
		WebhookURL:   "https://fh.test/webhook",
		StorePath:    filepath.Join(dir, "focushelper", "rchat-connection.json"),
	}
	if got, ok := FromEnv(); !ok || got != want {
		t.Errorf("FromEnv = %+v, %v; want %+v", got, ok, want)
	}
}

func TestAddr(t *testing.T) {
	t.Setenv("FOCUSHELPER_RCHAT_PLUGIN_ADDR", "")
	if got := Addr(); got != "127.0.0.1:9600" {
		t.Errorf("default Addr = %q", got)
	}
	t.Setenv("FOCUSHELPER_RCHAT_PLUGIN_ADDR", "0.0.0.0:9600")
	if got := Addr(); got != "0.0.0.0:9600" {
		t.Errorf("Addr = %q", got)
	}
}
