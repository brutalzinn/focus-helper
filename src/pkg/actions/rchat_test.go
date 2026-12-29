package actions

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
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

const oneConversationReply = `{"success":true,"data":{"conversation_id":"conv-1","conversation_created":false,"message_id":"m-1"}}`

func decodeObject(t *testing.T, raw string) map[string]any {
	t.Helper()
	var object map[string]any
	if err := json.Unmarshal([]byte(raw), &object); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return object
}

// sendRChatRequest runs one RCHAT_WAKEUP action with the given request object
// against a fake RChat answering reply. It returns the body RChat received and
// the remembered conversations.
func sendRChatRequest(t *testing.T, request, reply string) (map[string]any, []string) {
	t.Helper()
	st := webhookState(t)
	st.VarProcessor.RegisterHandler("subject", func(...string) string { return "Claude: focus-helper" })
	st.VarProcessor.RegisterHandler("level", func(...string) string { return "time_critical" })
	st.VarProcessor.RegisterHandler("command", func(...string) string { return "/private" })
	st.VarProcessor.RegisterHandler("empty", func(...string) string { return "" })
	Init(st)

	got := make(chan map[string]any, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/custom/messages" || r.Header.Get("Authorization") != "Bearer agent-token" {
			t.Errorf("request = %s %s, want an authorized POST /api/custom/messages", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		got <- body
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(reply))
	}))
	defer srv.Close()
	conn := &fakeConn{url: srv.URL, token: "agent-token"}
	useRChatPlugin(t, conn)

	// The shipped fields are set too: request must win and send none of them.
	action := models.ActionConfig{
		Type:           models.ActionRChatWakeup,
		ConversationID: "conv-ignored",
		ChannelID:      "ch-ignored",
		SourceName:     "focus-helper",
		Target:         "Ignored",
		Text:           "ignored",
		Metadata:       map[string]string{"source": "ignored"},
		Request:        decodeObject(t, request),
	}
	if err := executeRChatWakeup(action); err != nil {
		t.Fatal(err)
	}
	// The action is reused by every repeat, so its templates must survive.
	if want := decodeObject(t, request); !reflect.DeepEqual(action.Request, want) {
		t.Errorf("action request changed to %v, want %v", action.Request, want)
	}
	select {
	case body := <-got:
		return body, conn.conversations()
	default:
		t.Fatal("custom message was not sent")
		return nil, nil
	}
}

// One row per example of RChat's POST /api/custom/messages Swagger page.
func TestRChatWakeupRequestSwaggerExamples(t *testing.T) {
	tests := []struct{ name, request, want string }{
		{
			name:    "text",
			request: `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"Order A-1854 shipped"}`,
			want:    `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/wakeup Order A-1854 shipped"}`,
		},
		{
			name:    "in_conversation",
			request: `{"conversation_id":"837d321e-179f-47d7-b4c4-c626de77aaa7","content":"Order A-1854 shipped"}`,
			want:    `{"conversation_id":"837d321e-179f-47d7-b4c4-c626de77aaa7","content":"/wakeup Order A-1854 shipped"}`,
		},
		{
			name:    "to_agent",
			request: `{"to":"33333333-3333-4333-8333-000000000002","content":"Your report is ready"}`,
			want:    `{"to":"33333333-3333-4333-8333-000000000002","content":"/wakeup Your report is ready"}`,
		},
		{
			name:    "to_contact",
			request: `{"to":"c4558f95-3b24-4393-a8c1-6b7b29d1ba1b","content":"Your order shipped"}`,
			want:    `{"to":"c4558f95-3b24-4393-a8c1-6b7b29d1ba1b","content":"/wakeup Your order shipped"}`,
		},
		{
			name:    "reply",
			request: `{"conversation_id":"837d321e-179f-47d7-b4c4-c626de77aaa7","content":"On it","message_replied_id":"299116f4-946b-11f1-b30b-82d56d1466c7"}`,
			want:    `{"conversation_id":"837d321e-179f-47d7-b4c4-c626de77aaa7","content":"/wakeup On it","message_replied_id":"299116f4-946b-11f1-b30b-82d56d1466c7"}`,
		},
		{
			name:    "notify_permission",
			request: `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"Stock is low","notify":{"permissions":["company manage settings"]}}`,
			want:    `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/wakeup Stock is low","notify":{"permissions":["company manage settings"]}}`,
		},
		{
			name:    "notify_category",
			request: `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"Delivery at the gate","notify":{"categories":["33333333-3333-4333-8333-000000000077"]}}`,
			want:    `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/wakeup Delivery at the gate","notify":{"categories":["33333333-3333-4333-8333-000000000077"]}}`,
		},
		{
			name:    "notify_category_name",
			request: `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"New order waiting","notify":{"categories":["Vendas"]}}`,
			want:    `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/wakeup New order waiting","notify":{"categories":["Vendas"]}}`,
		},
		{
			name:    "notify_agent_name",
			request: `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"Call the client back","notify":{"users":["Maria Silva"]}}`,
			want:    `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/wakeup Call the client back","notify":{"users":["Maria Silva"]}}`,
		},
		{
			name:    "cmd_private",
			request: `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/private Check the payment before shipping"}`,
			want:    `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/private Check the payment before shipping"}`,
		},
		{
			name:    "wakeup_company",
			request: `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Fire alarm","content":"/wakeup Fire in the lobby","notify":{"roles":["agent"]}}`,
			want:    `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Fire alarm","content":"/wakeup Fire in the lobby","notify":{"roles":["agent"]}}`,
		},
		{
			name:    "wakeup_conversation",
			request: `{"conversation_id":"837d321e-179f-47d7-b4c4-c626de77aaa7","content":"/wakeup Fire in the lobby @everyone"}`,
			want:    `{"conversation_id":"837d321e-179f-47d7-b4c4-c626de77aaa7","content":"/wakeup Fire in the lobby @everyone"}`,
		},
		{
			name:    "wakeup_category",
			request: `{"conversation_id":"837d321e-179f-47d7-b4c4-c626de77aaa7","content":"/wakeup Delivery at the gate @Doormen"}`,
			want:    `{"conversation_id":"837d321e-179f-47d7-b4c4-c626de77aaa7","content":"/wakeup Delivery at the gate @Doormen"}`,
		},
		{
			name:    "wakeup_sales",
			request: `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/wakeup New order waiting @Vendas"}`,
			want:    `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/wakeup New order waiting @Vendas"}`,
		},
		{
			name:    "with_metadata",
			request: `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"Order A-1854 shipped","metadata":{"order_id":"A-1854"}}`,
			want:    `{"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","source_name":"Online store","content":"/wakeup Order A-1854 shipped","metadata":{"order_id":"A-1854"}}`,
		},
		{
			name:    "by_tag_name",
			request: `{"tags":["urgent"],"content":"The gate is closed for maintenance"}`,
			want:    `{"tags":["urgent"],"content":"/wakeup The gate is closed for maintenance"}`,
		},
		{
			name:    "by_tag_in_channel",
			request: `{"tags":["urgent"],"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","content":"The gate is closed for maintenance"}`,
			want:    `{"tags":["urgent"],"channel_id":"7c1e5a2b-1854-4c6e-9b3a-5d2f8e4a1c90","content":"/wakeup The gate is closed for maintenance"}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, remembered := sendRChatRequest(t, tt.request, oneConversationReply)
			if want := decodeObject(t, tt.want); !reflect.DeepEqual(got, want) {
				t.Errorf("body = %v, want %v", got, want)
			}
			if !slices.Equal(remembered, []string{"conv-1"}) {
				t.Errorf("remembered = %v, want [conv-1]", remembered)
			}
		})
	}
}

func TestRChatWakeupRequestExpandsVariables(t *testing.T) {
	got, _ := sendRChatRequest(t, `{
		"content": "%level% %subject%",
		"literal": false,
		"message_replied_id": null,
		"tags": ["%level%", "urgent"],
		"metadata": {"level": "%level%", "attempt": 2, "nested": [{"subject": "on %subject%"}], "%level%": "key"},
		"notify": {"categories": ["%subject%"]}
	}`, oneConversationReply)
	want := decodeObject(t, `{
		"content": "/wakeup time_critical Claude: focus-helper",
		"literal": false,
		"message_replied_id": null,
		"tags": ["time_critical", "urgent"],
		"metadata": {"level": "time_critical", "attempt": 2, "nested": [{"subject": "on Claude: focus-helper"}], "%level%": "key"},
		"notify": {"categories": ["Claude: focus-helper"]}
	}`)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
}

func TestRChatWakeupRequestContentPrefix(t *testing.T) {
	tests := []struct{ name, request, want string }{
		{"plain text", `{"to":"a","content":"hi"}`, `{"to":"a","content":"/wakeup hi"}`},
		{"wakeup command", `{"to":"a","content":"/wakeup hi"}`, `{"to":"a","content":"/wakeup hi"}`},
		{"other command", `{"to":"a","content":"/private hi"}`, `{"to":"a","content":"/private hi"}`},
		{"command from a variable", `{"to":"a","content":"%command% hi"}`, `{"to":"a","content":"/private hi"}`},
		{"no content", `{"to":"a"}`, `{"to":"a"}`},
		{"empty content", `{"to":"a","content":""}`, `{"to":"a","content":""}`},
		{"empty after expansion", `{"to":"a","content":"%empty%"}`, `{"to":"a","content":""}`},
		{"content is not a string", `{"to":"a","content":7}`, `{"to":"a","content":7}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, _ := sendRChatRequest(t, tt.request, oneConversationReply)
			if want := decodeObject(t, tt.want); !reflect.DeepEqual(got, want) {
				t.Errorf("body = %v, want %v", got, want)
			}
		})
	}
}

func TestRChatWakeupRequestRemembersEveryConversation(t *testing.T) {
	_, remembered := sendRChatRequest(t, `{"tags":["urgent"],"content":"hi"}`,
		`{"success":true,"data":{"messages":[{"conversation_id":"conv-1","message_id":"m-1"},{"conversation_id":"conv-2","message_id":"m-2"},{"conversation_id":"conv-3","message_id":"m-3"}],"count":3}}`)
	if want := []string{"conv-1", "conv-2", "conv-3"}; !slices.Equal(remembered, want) {
		t.Errorf("remembered = %v, want %v", remembered, want)
	}
}
