package plugin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func confirmedBody(conversationID string) string {
	conv := "null"
	if conversationID != "" {
		conv = `{"id":"` + conversationID + `"}`
	}
	return `{"id":"dlv-1","event":"wakeup.confirmed","created_at":"2026-12-28T22:00:00Z","data":{` +
		`"confirmation":{"id":"wc-1","status":"confirmed","confirmed_at":"2026-12-28T22:00:00Z","expires_at":"2026-12-28T22:05:00Z"},` +
		`"user":{"id":"u-1","name":"Roberto"},"conversation":` + conv + `,"links":{}}}`
}

func signedWebhook(body string, at time.Time, delivery string) *http.Request {
	stamp := strconv.FormatInt(at.Unix(), 10)
	mac := hmac.New(sha256.New, []byte(fakeSigning))
	mac.Write([]byte(stamp + "." + body))
	r := httptest.NewRequest(http.MethodPost, "/webhook", strings.NewReader(body))
	r.Header.Set("X-Webhook-Signature", hex.EncodeToString(mac.Sum(nil)))
	r.Header.Set("X-Webhook-Timestamp", stamp)
	r.Header.Set("X-Webhook-Delivery", delivery)
	return r
}

func serve(p *Plugin, r *http.Request) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	p.ServeHTTP(w, r)
	return w
}

func spyConfirmed(p *Plugin) *[]Confirmation {
	got := &[]Confirmation{}
	p.OnConfirmed = func(c Confirmation) { *got = append(*got, c) }
	return got
}

func TestWebhookAcksConfirmedWakeupOncePerDelivery(t *testing.T) {
	p := newConnectedPlugin(t, newFakeRChat(t))
	got := spyConfirmed(p)
	now := time.Now()
	want := Confirmation{ID: "wc-1", UserName: "Roberto", ConversationID: "conv-1", ConfirmedAt: "2026-12-28T22:00:00Z"}

	// The retry finds the wakeup pending again, so only the dedupe can stop it.
	for try := 1; try <= 2; try++ {
		p.RememberWakeup("conv-1", now)
		if w := serve(p, signedWebhook(confirmedBody("conv-1"), now, "dlv-1")); w.Code != http.StatusOK {
			t.Fatalf("try %d: status = %d, want 200", try, w.Code)
		}
		if len(*got) != 1 || (*got)[0] != want {
			t.Fatalf("try %d: confirmations = %+v, want one %+v", try, *got, want)
		}
	}
}

func TestWebhookBearerJWT(t *testing.T) {
	fake := newFakeRChat(t)
	for name, tc := range map[string]struct {
		auth       string
		code, acks int
	}{
		"valid":      {"Bearer " + fake.jwt(t, "JWT", fake.serviceClaims()), 200, 1},
		"wrong aud":  {"Bearer " + fake.jwt(t, "JWT", with(fake.serviceClaims(), "aud", "client-2")), 401, 0},
		"not bearer": {"Basic abc", 401, 0},
		"absent":     {"", 200, 1},
	} {
		p := newConnectedPlugin(t, fake)
		got := spyConfirmed(p)
		p.RememberWakeup("conv-1", time.Now())
		r := signedWebhook(confirmedBody("conv-1"), time.Now(), "dlv-1")
		if tc.auth != "" {
			r.Header.Set("Authorization", tc.auth)
		}
		if w := serve(p, r); w.Code != tc.code || len(*got) != tc.acks {
			t.Errorf("%s: status = %d acks = %d, want %d and %d", name, w.Code, len(*got), tc.code, tc.acks)
		}
	}
}

func TestWebhookRejectsBadSignatureAndStaleTimestamp(t *testing.T) {
	p := newConnectedPlugin(t, newFakeRChat(t))
	got := spyConfirmed(p)
	now := time.Now()
	p.RememberWakeup("conv-1", now)

	bad := signedWebhook(confirmedBody("conv-1"), now, "dlv-1")
	bad.Header.Set("X-Webhook-Signature", strings.Repeat("0", 64))
	unsigned := signedWebhook(confirmedBody("conv-1"), now, "dlv-2")
	unsigned.Header.Del("X-Webhook-Signature")
	for name, r := range map[string]*http.Request{
		"bad signature": bad,
		"no signature":  unsigned,
		"6 minutes old": signedWebhook(confirmedBody("conv-1"), now.Add(-6*time.Minute), "dlv-3"),
	} {
		if w := serve(p, r); w.Code != http.StatusUnauthorized {
			t.Errorf("%s: status = %d, want 401", name, w.Code)
		}
	}
	if len(*got) != 0 {
		t.Errorf("confirmations = %+v, want none", *got)
	}
}

func TestWebhookIgnoresOtherConversationsAndEvents(t *testing.T) {
	p := newConnectedPlugin(t, newFakeRChat(t))
	got := spyConfirmed(p)
	now := time.Now()
	p.RememberWakeup("conv-1", now)
	p.RememberWakeup("conv-old", now.Add(-PendingTTL-time.Minute))

	for name, body := range map[string]string{
		"foreign conversation": confirmedBody("conv-other"),
		"old wakeup":           confirmedBody("conv-old"),
		"no conversation":      confirmedBody(""),
		"other event":          strings.Replace(confirmedBody("conv-1"), "wakeup.confirmed", "message.created", 1),
	} {
		if w := serve(p, signedWebhook(body, now, "dlv-"+name)); w.Code != http.StatusOK {
			t.Errorf("%s: status = %d, want 200", name, w.Code)
		}
	}
	if len(*got) != 0 {
		t.Errorf("confirmations = %+v, want none", *got)
	}
}

func TestWebhookPluginDisconnectedClearsConnection(t *testing.T) {
	p := newConnectedPlugin(t, newFakeRChat(t))
	body := `{"id":"dlv-1","event":"plugin.disconnected","data":{"plugin":{"id":"client-1","name":"Focus Helper"}}}`
	if w := serve(p, signedWebhook(body, time.Now(), "dlv-1")); w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	assertDisconnected(t, p)
}

func assertDisconnected(t *testing.T, p *Plugin) {
	t.Helper()
	if c := p.Connected(); c != nil {
		t.Errorf("Connected() = %+v, want nil", c)
	}
	if _, err := os.Stat(p.cfg.StorePath); !os.IsNotExist(err) {
		t.Errorf("connection file still there (%v)", err)
	}
}

func TestWebhookNotConnected(t *testing.T) {
	p := newTestPlugin(t, newFakeRChat(t))
	if w := serve(p, signedWebhook(confirmedBody("conv-1"), time.Now(), "dlv-1")); w.Code != http.StatusServiceUnavailable {
		t.Errorf("POST status = %d, want 503", w.Code)
	}
	if w := get(p, "/webhook"); w.Code != http.StatusOK || w.Body.String() != "ok" {
		t.Errorf("GET = %d %q, want 200 ok", w.Code, w.Body.String())
	}
}
