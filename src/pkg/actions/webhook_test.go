package actions

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/state"
	"focus-helper/src/pkg/variables"
)

func webhookState(t *testing.T) *state.AppState {
	t.Helper()
	st := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			ProfileName: "default",
			Username:    "Pilot",
			Speech:      models.SpeechConfig{Volume: 1},
		},
		VarProcessor: variables.NewProcessor(),
	})
	st.Hyperfocus = &models.HyperfocusState{Level: "time_critical", StartTime: time.Now().Add(-3 * time.Hour)}
	st.SetSubject("Claude: focus-helper")
	st.StartUsage(time.Now().Add(-3 * time.Hour))
	return st
}

func TestRChatWebhookPayload(t *testing.T) {
	st := webhookState(t)
	Init(st)

	type received struct {
		Auth string
		Body map[string]any
	}
	got := make(chan received, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode: %v", err)
		}
		got <- received{Auth: r.Header.Get("Authorization"), Body: body}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	enabled := true
	ExecuteSequence([]models.ActionConfig{{
		Type:    models.ActionRChatWebhook,
		Enabled: &enabled,
		URL:     srv.URL,
		Headers: map[string]string{"Authorization": "Bearer test-token"},
		Body:    map[string]string{"message": "hello"},
	}})

	select {
	case r := <-got:
		if r.Auth != "Bearer test-token" {
			t.Errorf("Authorization = %q", r.Auth)
		}
		checks := map[string]string{
			"level":   "time_critical",
			"subject": "Claude: focus-helper",
			"profile": "default",
			"source":  "focus-helper",
			"message": "hello",
		}
		for key, want := range checks {
			if value, ok := r.Body[key].(string); !ok || value != want {
				t.Errorf("%s = %v, want %q", key, r.Body[key], want)
			}
		}
		if _, ok := r.Body["timestamp"].(string); !ok {
			t.Errorf("timestamp missing: %v", r.Body)
		}
		if seconds, ok := r.Body["duration_seconds"].(float64); !ok || seconds < 10000 {
			t.Errorf("duration_seconds = %v", r.Body["duration_seconds"])
		}
	case <-time.After(5 * time.Second):
		t.Fatal("webhook was not delivered")
	}
}

func TestDisabledWebhookIsSkipped(t *testing.T) {
	st := webhookState(t)
	Init(st)
	hit := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit <- struct{}{}
	}))
	defer srv.Close()

	disabled := false
	ExecuteSequence([]models.ActionConfig{{
		Type:    models.ActionRChatWebhook,
		Enabled: &disabled,
		URL:     srv.URL,
	}})

	select {
	case <-hit:
		t.Fatal("disabled webhook was sent")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestWebhookDoesNotGateListening(t *testing.T) {
	st := webhookState(t)
	Init(st)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()

	ExecuteSequence([]models.ActionConfig{{Type: models.ActionWebHook, URL: srv.URL}})
	if !st.Listening() {
		t.Fatal("a webhook-only sequence must not stop activity listening")
	}
}
