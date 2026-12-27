package actions

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"focus-helper/src/pkg/models"
)

func TestRChatWakeupActionPostsCustomMessage(t *testing.T) {
	st := webhookState(t)
	// The daemon registers this handler in main.go; webhookState has none.
	st.VarProcessor.RegisterHandler("subject", func(...string) string { return "Claude: focus-helper" })
	Init(st)

	type hit struct {
		Path string
		Auth string
		Body map[string]any
	}
	got := make(chan hit, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got <- hit{Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Body: body}
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"success":true,"data":{"conversation_id":"conv-1","conversation_created":true,"message_id":"m-1"}}`))
	}))
	defer srv.Close()

	enabled := true
	ExecuteSequence([]models.ActionConfig{{
		Type:       models.ActionRChatWakeup,
		Enabled:    &enabled,
		URL:        srv.URL,
		Headers:    map[string]string{"Authorization": "Bearer test-token"},
		ChannelID:  "ch-1",
		SourceName: "focus-helper",
		Target:     "Hiperfoco",
		Text:       "Hiperfocus on %subject%.",
		Metadata:   map[string]string{"source": "focus-helper", "subject": "%subject%"},
	}})

	select {
	case h := <-got:
		if h.Path != "/api/custom/messages" || h.Auth != "Bearer test-token" {
			t.Errorf("request = %+v", h)
		}
		if h.Body["channel_id"] != "ch-1" || h.Body["source_name"] != "focus-helper" {
			t.Errorf("body = %v", h.Body)
		}
		if h.Body["content"] != "/wakeup Hiperfocus on Claude: focus-helper. @Hiperfoco" {
			t.Errorf("content = %q (adjust to the exact %%subject%% value if the state changed)", h.Body["content"])
		}
		if h.Body["metadata"].(map[string]any)["subject"] != "Claude: focus-helper" {
			t.Errorf("metadata = %v", h.Body["metadata"])
		}
	case <-time.After(3 * time.Second):
		t.Fatal("custom message was not sent")
	}
}

func TestRChatWakeupDisabledIsSkipped(t *testing.T) {
	st := webhookState(t)
	Init(st)

	hit := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit <- struct{}{} }))
	defer srv.Close()

	disabled := false
	ExecuteSequence([]models.ActionConfig{{Type: models.ActionRChatWakeup, Enabled: &disabled, URL: srv.URL, ChannelID: "ch-1", Headers: map[string]string{"Authorization": "Bearer x"}}})

	select {
	case <-hit:
		t.Fatal("disabled wakeup action called RChat")
	case <-time.After(100 * time.Millisecond):
	}
}

func TestRChatWakeupMissingConfigIsSkipped(t *testing.T) {
	st := webhookState(t)
	Init(st)

	hit := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit <- struct{}{} }))
	defer srv.Close()

	ExecuteSequence([]models.ActionConfig{{Type: models.ActionRChatWakeup, URL: srv.URL, Headers: map[string]string{"Authorization": "Bearer x"}}})

	select {
	case <-hit:
		t.Fatal("wakeup action without channel_id called RChat")
	case <-time.After(100 * time.Millisecond):
	}
}
