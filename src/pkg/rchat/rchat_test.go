package rchat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type recorded struct {
	Method string
	Path   string
	Auth   string
	Body   map[string]any
}

type fakeRChat struct {
	mu      sync.Mutex
	got     []recorded
	status  int
	respond string
}

func (f *fakeRChat) server(t *testing.T) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		f.mu.Lock()
		f.got = append(f.got, recorded{Method: r.Method, Path: r.URL.Path, Auth: r.Header.Get("Authorization"), Body: body})
		status, respond := f.status, f.respond
		f.mu.Unlock()
		if status == 0 {
			status = http.StatusCreated
		}
		if respond == "" {
			respond = `{"success":true,"data":{"conversation_id":"conv-1","conversation_created":true,"message_id":"m-1"}}`
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(respond))
	}))
}

func TestSendWakeupPostsCustomMessage(t *testing.T) {
	fake := &fakeRChat{}
	srv := fake.server(t)
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Token: "tok"}
	res, err := c.SendWakeup(context.Background(), WakeupRequest{
		ChannelID:  "ch-1",
		SourceName: "focus-helper",
		Target:     "Hiperfoco",
		Text:       "Hiperfocus alert: take a break now.",
		Metadata:   map[string]string{"source": "focus-helper", "level": "time_critical"},
	})
	if err != nil {
		t.Fatalf("SendWakeup: %v", err)
	}
	if res.ConversationID != "conv-1" || res.MessageID != "m-1" || !res.ConversationCreated {
		t.Errorf("result = %+v", res)
	}
	if len(fake.got) != 1 {
		t.Fatalf("requests = %d, want 1", len(fake.got))
	}
	got := fake.got[0]
	if got.Method != http.MethodPost || got.Path != "/api/custom/messages" || got.Auth != "Bearer tok" {
		t.Errorf("request = %+v", got)
	}
	if got.Body["channel_id"] != "ch-1" || got.Body["source_name"] != "focus-helper" {
		t.Errorf("body = %v", got.Body)
	}
	if _, ok := got.Body["conversation_id"]; ok {
		t.Errorf("body = %v, want no conversation_id", got.Body)
	}
	if got.Body["content"] != "/wakeup Hiperfocus alert: take a break now. @Hiperfoco" {
		t.Errorf("content = %q", got.Body["content"])
	}
	meta, _ := got.Body["metadata"].(map[string]any)
	if meta["level"] != "time_critical" {
		t.Errorf("metadata = %v", got.Body["metadata"])
	}
}

func TestSendWakeupPostsToExistingConversation(t *testing.T) {
	fake := &fakeRChat{respond: `{"success":true,"data":{"conversation_id":"conv-9","conversation_created":false,"message_id":"m-1"}}`}
	srv := fake.server(t)
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Token: "tok"}
	// The shipped profiles always carry a source_name: conversation_id wins.
	res, err := c.SendWakeup(context.Background(), WakeupRequest{
		ConversationID: "conv-9",
		ChannelID:      "ch-1",
		SourceName:     "focus-helper",
		Target:         "Paciente",
		Text:           "Take a break now.",
		Metadata:       map[string]string{"source": "focus-helper"},
	})
	if err != nil {
		t.Fatalf("SendWakeup: %v", err)
	}
	if res.ConversationID != "conv-9" || res.ConversationCreated {
		t.Errorf("result = %+v", res)
	}
	if len(fake.got) != 1 {
		t.Fatalf("requests = %d, want 1", len(fake.got))
	}
	want := map[string]any{
		"conversation_id": "conv-9",
		"content":         "/wakeup Take a break now. @Paciente",
		"metadata":        map[string]any{"source": "focus-helper"},
	}
	if got := fake.got[0].Body; !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
}

func TestSendWakeupDoesNotDoublePrefix(t *testing.T) {
	fake := &fakeRChat{}
	srv := fake.server(t)
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Token: "tok"}
	if _, err := c.SendWakeup(context.Background(), WakeupRequest{
		ChannelID: "ch-1", SourceName: "focus-helper", Target: "@Hiperfoco", Text: "/wakeup already prefixed",
	}); err != nil {
		t.Fatal(err)
	}
	if got := fake.got[0].Body["content"]; got != "/wakeup already prefixed @Hiperfoco" {
		t.Errorf("content = %q", got)
	}
}

func TestSendWakeupAcceptsMultipleTargets(t *testing.T) {
	fake := &fakeRChat{}
	srv := fake.server(t)
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Token: "tok"}
	if _, err := c.SendWakeup(context.Background(), WakeupRequest{
		ChannelID: "ch-1", SourceName: "focus-helper", Target: "Hiperfoco,@Alertas", Text: "hi",
	}); err != nil {
		t.Fatal(err)
	}
	if got := fake.got[0].Body["content"]; got != "/wakeup hi @Hiperfoco,@Alertas" {
		t.Errorf("content = %q", got)
	}
}

func TestSendWakeupErrorCarriesRChatCode(t *testing.T) {
	fake := &fakeRChat{status: http.StatusUnprocessableEntity, respond: `{"success":false,"error":{"code":"WAKEUP_UNKNOWN_CATEGORY","message":"Unknown wakeup category: @Nope"}}`}
	srv := fake.server(t)
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Token: "tok"}
	_, err := c.SendWakeup(context.Background(), WakeupRequest{ChannelID: "ch-1", SourceName: "focus-helper", Target: "Nope", Text: "hi"})
	if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "WAKEUP_UNKNOWN_CATEGORY") {
		t.Fatalf("err = %v, want status 422 + WAKEUP_UNKNOWN_CATEGORY", err)
	}
}
