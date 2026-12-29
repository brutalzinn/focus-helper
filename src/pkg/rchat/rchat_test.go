package rchat

import (
	"context"
	"encoding/json"
	"fmt"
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

func TestSendMessagePostsExactBody(t *testing.T) {
	fake := &fakeRChat{}
	srv := fake.server(t)
	defer srv.Close()

	body := map[string]any{
		"conversation_id":    "conv-1",
		"content":            "On it <b>&</b>",
		"literal":            true,
		"message_replied_id": nil,
		"notify":             map[string]any{"roles": []any{"agent"}},
		"metadata":           map[string]any{"attempt": 2.0},
	}
	c := &Client{BaseURL: srv.URL + "/", Token: "tok"}
	res, err := c.SendMessage(context.Background(), body)
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if len(fake.got) != 1 {
		t.Fatalf("requests = %d, want 1", len(fake.got))
	}
	got := fake.got[0]
	if got.Method != http.MethodPost || got.Path != "/api/custom/messages" || got.Auth != "Bearer tok" {
		t.Errorf("request = %+v", got)
	}
	if !reflect.DeepEqual(got.Body, body) {
		t.Errorf("body = %v, want %v", got.Body, body)
	}
	want := WakeupResult{ConversationID: "conv-1", MessageID: "m-1", ConversationCreated: true, ConversationIDs: []string{"conv-1"}}
	if !reflect.DeepEqual(res, want) {
		t.Errorf("result = %+v, want %+v", res, want)
	}
}

func TestSendMessageReadsEveryTaggedConversation(t *testing.T) {
	// 1000 conversations: the reply is larger than 64 KiB.
	var messages []map[string]string
	var want []string
	for i := range 1000 {
		id := fmt.Sprintf("837d321e-179f-47d7-b4c4-%012d", i)
		messages = append(messages, map[string]string{"conversation_id": id, "message_id": id})
		want = append(want, id)
	}
	reply, err := json.Marshal(map[string]any{"success": true, "data": map[string]any{"messages": messages, "count": len(messages)}})
	if err != nil {
		t.Fatal(err)
	}
	fake := &fakeRChat{respond: string(reply)}
	srv := fake.server(t)
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Token: "tok"}
	res, err := c.SendMessage(context.Background(), map[string]any{"tags": []any{"urgent"}, "content": "hi"})
	if err != nil {
		t.Fatalf("SendMessage: %v", err)
	}
	if !reflect.DeepEqual(res.ConversationIDs, want) {
		t.Errorf("ConversationIDs has %d ids, want %d", len(res.ConversationIDs), len(want))
	}
}

func TestSendMessageErrorCarriesRChatCode(t *testing.T) {
	fake := &fakeRChat{status: http.StatusUnprocessableEntity, respond: `{"success":false,"error":{"code":"NO_TAGGED_CONVERSATIONS"}}`}
	srv := fake.server(t)
	defer srv.Close()

	c := &Client{BaseURL: srv.URL, Token: "tok"}
	_, err := c.SendMessage(context.Background(), map[string]any{"tags": []any{"nope"}, "content": "hi"})
	if err == nil || !strings.Contains(err.Error(), "422") || !strings.Contains(err.Error(), "NO_TAGGED_CONVERSATIONS") {
		t.Fatalf("err = %v, want status 422 + NO_TAGGED_CONVERSATIONS", err)
	}
}
