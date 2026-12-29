package plugin

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestManifestServedWhetherConnectedOrNot(t *testing.T) {
	p := New(Config{}, nil)
	w := httptest.NewRecorder()
	p.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/.well-known/rchat-plugin.json", nil))
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("status=%d type=%q", w.Code, w.Header().Get("Content-Type"))
	}
	var m map[string]any
	if err := json.Unmarshal(w.Body.Bytes(), &m); err != nil {
		t.Fatal(err)
	}
	if m["connect_uri"] != "/connect" || m["backchannel_logout_uri"] != "/api/auth/backchannel-logout" {
		t.Errorf("manifest = %v", m)
	}
	kinds, _ := m["kinds"].([]any)
	events, _ := m["events"].([]any)
	if len(kinds) != 1 || kinds[0] != "agent" || len(events) != 2 || events[0] != "wakeup.confirmed" || events[1] != "plugin.disconnected" {
		t.Errorf("kinds/events = %v / %v", kinds, events)
	}
}
