package plugin

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"
)

// newConnectedPlugin starts from a saved connection, like a daemon restart.
func newConnectedPlugin(t *testing.T, fake *fakeRChat) *Plugin {
	t.Helper()
	cfg := newTestPlugin(t, fake).cfg
	conn := &Connection{URL: fake.URL, Token: fakeAgentTok, SigningKey: fakeSigning, AgentID: fakeAgentID}
	if err := SaveConnection(cfg.StorePath, conn); err != nil {
		t.Fatal(err)
	}
	return New(cfg, conn)
}

func (f *fakeRChat) jwksFetches() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.jwksHits
}

func with(claims map[string]any, key string, value any) map[string]any {
	claims[key] = value
	return claims
}

func (f *fakeRChat) logoutClaims() map[string]any {
	return with(f.serviceClaims(), "events", map[string]any{"http://schemas.openid.net/event/backchannel-logout": map[string]any{}})
}

func TestVerifyServiceToken(t *testing.T) {
	fake := newFakeRChat(t)
	ctx := context.Background()

	for name, claims := range map[string]map[string]any{
		"aud string": fake.serviceClaims(),
		"aud list":   with(fake.serviceClaims(), "aud", []string{"other", fakeClientID}),
	} {
		got := newConnectedPlugin(t, fake).verifyServiceToken(ctx, fake.jwt(t, "JWT", claims))
		if got == nil || got["sub"] != fakeAgentID {
			t.Errorf("%s: claims = %v, want sub %s", name, got, fakeAgentID)
		}
	}

	parts := strings.Split(fake.jwt(t, "JWT", fake.serviceClaims()), ".")
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		t.Fatal(err)
	}
	sig[0] ^= 0xff
	tampered := parts[0] + "." + parts[1] + "." + base64.RawURLEncoding.EncodeToString(sig)

	for name, tok := range map[string]string{
		"wrong aud":    fake.jwt(t, "JWT", with(fake.serviceClaims(), "aud", "client-2")),
		"wrong tenant": fake.jwt(t, "JWT", with(fake.serviceClaims(), "tenant", "other.test")),
		"expired":      fake.jwt(t, "JWT", with(fake.serviceClaims(), "exp", time.Now().Add(-time.Second).Unix())),
		"no exp":       fake.jwt(t, "JWT", with(fake.serviceClaims(), "exp", nil)),
		"HS256":        fake.signJWT(t, map[string]any{"alg": "HS256", "kid": "rchat-oauth", "typ": "JWT"}, fake.serviceClaims()),
		"tampered":     tampered,
		"not a JWT":    "abc",
	} {
		if got := newConnectedPlugin(t, fake).verifyServiceToken(ctx, tok); got != nil {
			t.Errorf("%s: claims = %v, want nil", name, got)
		}
	}

	if got := newTestPlugin(t, fake).verifyServiceToken(ctx, fake.jwt(t, "JWT", fake.serviceClaims())); got != nil {
		t.Errorf("not connected: claims = %v, want nil", got)
	}
}

func TestUnknownKidRefetchesJWKSAtMostEvery30s(t *testing.T) {
	fake := newFakeRChat(t)
	p := newConnectedPlugin(t, fake)
	now := time.Now()
	p.now = func() time.Time { return now }
	tok := fake.signJWT(t, map[string]any{"alg": "RS256", "kid": "rotated", "typ": "JWT"}, fake.serviceClaims())

	for _, step := range []struct {
		after time.Duration
		want  int
	}{
		{0, 2}, // first load + one refetch
		{time.Second, 2},
		{30 * time.Second, 3},
	} {
		now = now.Add(step.after)
		if got := p.verifyServiceToken(context.Background(), tok); got != nil {
			t.Fatalf("claims = %v, want nil", got)
		}
		if got := fake.jwksFetches(); got != step.want {
			t.Errorf("after %s: JWKS fetches = %d, want %d", step.after, got, step.want)
		}
	}
}

func TestVerifyLogoutToken(t *testing.T) {
	fake := newFakeRChat(t)
	p := newConnectedPlugin(t, fake)
	ctx := context.Background()

	if got := p.verifyLogoutToken(ctx, fake.jwt(t, "logout+jwt", fake.logoutClaims())); got == nil {
		t.Error("valid logout token rejected")
	}
	for name, tok := range map[string]string{
		"typ JWT":       fake.jwt(t, "JWT", fake.logoutClaims()),
		"nonce":         fake.jwt(t, "logout+jwt", with(fake.logoutClaims(), "nonce", "n-1")),
		"missing event": fake.jwt(t, "logout+jwt", fake.serviceClaims()),
		"wrong aud":     fake.jwt(t, "logout+jwt", with(fake.logoutClaims(), "aud", "client-2")),
	} {
		if got := p.verifyLogoutToken(ctx, tok); got != nil {
			t.Errorf("%s: claims = %v, want nil", name, got)
		}
	}
}
