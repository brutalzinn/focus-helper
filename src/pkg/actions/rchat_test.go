package actions

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync"
	"testing"
	"time"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/rchat/plugin"
)

// fakeConn is the RChat plugin seen by the action; an empty url means the
// plugin is not connected.
type fakeConn struct {
	url   string
	token string

	mu         sync.Mutex
	remembered []string
}

func (f *fakeConn) Connected() *plugin.Connection {
	if f.url == "" {
		return nil
	}
	return &plugin.Connection{URL: f.url, Token: f.token}
}

func (f *fakeConn) RememberWakeup(conversationID string, _ time.Time) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.remembered = append(f.remembered, conversationID)
}

func (f *fakeConn) ConnectURL() string { return "https://focus.example/connect" }

func (f *fakeConn) conversations() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.remembered)
}

// useRChatPlugin wires p for one test only.
func useRChatPlugin(t *testing.T, p RChatPlugin) {
	t.Helper()
	previous := rchatPlugin
	t.Cleanup(func() { SetRChatPlugin(previous) })
	SetRChatPlugin(p)
}

func TestRChatWakeupSendsThroughPluginConnection(t *testing.T) {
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
	conn := &fakeConn{url: srv.URL, token: "agent-token"}
	useRChatPlugin(t, conn)

	enabled := true
	ExecuteSequence([]models.ActionConfig{{
		Type:       models.ActionRChatWakeup,
		Enabled:    &enabled,
		ChannelID:  "ch-1",
		SourceName: "focus-helper",
		Target:     "Hiperfoco",
		Text:       "Hiperfocus on %subject%.",
		Metadata:   map[string]string{"source": "focus-helper", "subject": "%subject%"},
	}})

	select {
	case h := <-got:
		if h.Path != "/api/custom/messages" || h.Auth != "Bearer agent-token" {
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
	if got := conn.conversations(); !slices.Equal(got, []string{"conv-1"}) {
		t.Errorf("remembered = %v, want [conv-1]", got)
	}
}

func TestRChatWakeupSendsToExistingConversation(t *testing.T) {
	Init(webhookState(t))

	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		got <- body
		w.WriteHeader(http.StatusCreated)
		// A different id than the one sent: the returned one must be remembered.
		_, _ = w.Write([]byte(`{"success":true,"data":{"conversation_id":"conv-returned","conversation_created":false,"message_id":"m-1"}}`))
	}))
	defer srv.Close()
	conn := &fakeConn{url: srv.URL, token: "agent-token"}
	useRChatPlugin(t, conn)

	if err := executeRChatWakeup(models.ActionConfig{
		Type:           models.ActionRChatWakeup,
		ConversationID: " conv-9 ",
		SourceName:     "focus-helper",
		Target:         "Paciente",
		Text:           "Take a break now.",
	}); err != nil {
		t.Fatal(err)
	}

	select {
	case body := <-got:
		if body["conversation_id"] != "conv-9" || body["content"] != "/wakeup Take a break now. @Paciente" {
			t.Errorf("body = %v", body)
		}
		for _, key := range []string{"channel_id", "source_name"} {
			if _, ok := body[key]; ok {
				t.Errorf("body = %v, want no %s", body, key)
			}
		}
	default:
		t.Fatal("custom message was not sent")
	}
	if got := conn.conversations(); !slices.Equal(got, []string{"conv-returned"}) {
		t.Errorf("remembered = %v, want [conv-returned]", got)
	}
}

func TestRChatWakeupSkipsWhenPluginNotConnected(t *testing.T) {
	for name, p := range map[string]RChatPlugin{"no plugin": nil, "no connection": &fakeConn{}} {
		t.Run(name, func(t *testing.T) {
			Init(webhookState(t))
			useRChatPlugin(t, p)

			hit := make(chan struct{}, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit <- struct{}{} }))
			defer srv.Close()

			// A leftover url and token in the profile must not be used.
			err := executeRChatWakeup(models.ActionConfig{
				Type:      models.ActionRChatWakeup,
				URL:       srv.URL,
				Headers:   map[string]string{"Authorization": "Bearer x"},
				ChannelID: "ch-1",
				Target:    "Hiperfoco",
			})
			if err != nil {
				t.Errorf("err = %v, want nil", err)
			}

			select {
			case <-hit:
				t.Fatal("wakeup was sent without a plugin connection")
			case <-time.After(100 * time.Millisecond):
			}
		})
	}
}

func TestRChatWakeupDisabledIsSkipped(t *testing.T) {
	st := webhookState(t)
	Init(st)

	hit := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hit <- struct{}{} }))
	defer srv.Close()
	useRChatPlugin(t, &fakeConn{url: srv.URL, token: "agent-token"})

	disabled := false
	ExecuteSequence([]models.ActionConfig{{Type: models.ActionRChatWakeup, Enabled: &disabled, ChannelID: "ch-1", Target: "Hiperfoco"}})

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
	useRChatPlugin(t, &fakeConn{url: srv.URL, token: "agent-token"})

	ExecuteSequence([]models.ActionConfig{
		{Type: models.ActionRChatWakeup, Target: "Hiperfoco"},
		{Type: models.ActionRChatWakeup, ConversationID: "conv-9"},
	})

	select {
	case <-hit:
		t.Fatal("wakeup action without a conversation or target called RChat")
	case <-time.After(100 * time.Millisecond):
	}
}
