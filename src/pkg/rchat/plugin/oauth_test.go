package plugin

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"reflect"
	"testing"
)

func newTestPlugin(t *testing.T, fake *fakeRChat) *Plugin {
	t.Helper()
	return New(Config{
		Domain:       fake.host(),
		ClientID:     fakeClientID,
		ClientSecret: fakeSecret,
		RedirectURI:  "https://fh.test/oauth/callback",
		WebhookURL:   "https://fh.test/webhook",
		StorePath:    filepath.Join(t.TempDir(), "c.json"),
		HTTPClient:   fake.Client(),
	}, nil)
}

func get(p *Plugin, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest(http.MethodGet, target, nil))
	return w
}

// beginConnect calls /connect and returns the authorize URL RChat is sent to.
func beginConnect(t *testing.T, p *Plugin, returnTo string) *url.URL {
	t.Helper()
	w := get(p, "/connect?returnTo="+url.QueryEscape(returnTo))
	if w.Code != http.StatusFound {
		t.Fatalf("/connect status = %d, want 302", w.Code)
	}
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func finishConnect(t *testing.T, p *Plugin, state string) string {
	t.Helper()
	w := get(p, "/oauth/callback?code="+fakeCode+"&state="+url.QueryEscape(state))
	if w.Code != http.StatusFound {
		t.Fatalf("/oauth/callback status = %d body = %q, want 302", w.Code, w.Body.String())
	}
	return w.Header().Get("Location")
}

func TestConnectFlowStoresAgentConnectionAndRegistersWebhook(t *testing.T) {
	fake := newFakeRChat(t)
	p := newTestPlugin(t, fake)
	settings := fake.URL + "/company/settings"

	// The second round is a reconnect: the webhook must not be registered again.
	for round := 1; round <= 2; round++ {
		authorize := beginConnect(t, p, settings)
		if authorize.Scheme != "https" || authorize.Host != fake.host() || authorize.Path != "/oauth/authorize" {
			t.Fatalf("round %d: authorize URL = %s", round, authorize)
		}
		q := authorize.Query()
		for name, want := range map[string]string{
			"client_id":     fakeClientID,
			"response_type": "code",
			"scope":         "profile",
			"redirect_uri":  "https://fh.test/oauth/callback",
		} {
			if got := q.Get(name); got != want {
				t.Errorf("round %d: %s = %q, want %q", round, name, got, want)
			}
		}
		if q.Get("state") == "" {
			t.Fatalf("round %d: empty state", round)
		}
		if got := finishConnect(t, p, q.Get("state")); got != settings {
			t.Errorf("round %d: callback redirects to %q, want %q", round, got, settings)
		}

		want := Connection{URL: fake.URL, Token: fakeAgentTok, SigningKey: fakeSigning, AgentID: fakeAgentID, AgentName: "Focus Helper"}
		if got := p.Connected(); got == nil || *got != want {
			t.Fatalf("round %d: Connected() = %+v, want %+v", round, got, want)
		}
		if got, err := LoadConnection(p.cfg.StorePath); err != nil || got == nil || *got != want {
			t.Fatalf("round %d: stored = %+v, %v; want %+v", round, got, err, want)
		}

		fake.mu.Lock()
		hooks := append([]map[string]any(nil), fake.webhooks...)
		fake.mu.Unlock()
		wantHooks := []map[string]any{{
			"url":    "https://fh.test/webhook",
			"events": []any{"wakeup.confirmed", "plugin.disconnected"},
		}}
		if !reflect.DeepEqual(hooks, wantHooks) {
			t.Fatalf("round %d: webhooks = %v, want %v", round, hooks, wantHooks)
		}
	}
}

func TestCallbackRejectsUnknownState(t *testing.T) {
	p := newTestPlugin(t, newFakeRChat(t))
	if w := get(p, "/oauth/callback?code="+fakeCode+"&state=nope"); w.Code != http.StatusBadRequest {
		t.Errorf("status = %d, want 400", w.Code)
	}
	if c := p.Connected(); c != nil {
		t.Errorf("Connected() = %+v, want nil", c)
	}
}

func TestConnectReturnToMustBeOnRChatOrigin(t *testing.T) {
	fake := newFakeRChat(t)
	p := newTestPlugin(t, fake)
	state := beginConnect(t, p, "https://evil.test/x").Query().Get("state")
	if got, want := finishConnect(t, p, state), fake.URL+"/company/settings"; got != want {
		t.Errorf("callback redirects to %q, want %q", got, want)
	}
}
