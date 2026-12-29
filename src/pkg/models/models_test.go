package models

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

type Ex struct {
	S Duration
	I Duration
}

func Test_If_Decode_Duration(t *testing.T) {
	var ex Ex
	in := strings.NewReader(`{"S": "15s350ms", "I": 400000}`)
	err := json.NewDecoder(in).Decode(&ex)
	if err != nil {
		t.Log(err)
	}
	t.Log("Decoded:", ex)

	out, err := json.Marshal(ex)
	if err != nil {
		panic(err)
	}

	t.Log("Encoded:", string(out))
}

func TestActionConfigRChatWakeupFields(t *testing.T) {
	raw := `{"type":"RCHAT_WAKEUP","url":"https://chatme.rchat.tech","channel_id":"ch-1","source_name":"focus-helper","target":"Hiperfoco","text":"hi","metadata":{"source":"focus-helper","level":"%level%"}}`
	var a ActionConfig
	if err := json.Unmarshal([]byte(raw), &a); err != nil {
		t.Fatal(err)
	}
	if a.Type != ActionRChatWakeup {
		t.Errorf("type = %q, want RCHAT_WAKEUP", a.Type)
	}
	if a.ChannelID != "ch-1" || a.SourceName != "focus-helper" || a.Target != "Hiperfoco" {
		t.Errorf("fields = %+v", a)
	}
	if a.Metadata["source"] != "focus-helper" {
		t.Errorf("metadata = %+v", a.Metadata)
	}
}

func TestActionConfigConversationID(t *testing.T) {
	var a ActionConfig
	if err := json.Unmarshal([]byte(`{"type":"RCHAT_WAKEUP","conversation_id":"conv-1"}`), &a); err != nil {
		t.Fatal(err)
	}
	if a.ConversationID != "conv-1" {
		t.Errorf("ConversationID = %q, want conv-1", a.ConversationID)
	}

	for id, want := range map[string]bool{"conv-1": true, "": false} {
		out, err := json.Marshal(ActionConfig{Type: ActionRChatWakeup, ConversationID: id})
		if err != nil {
			t.Fatal(err)
		}
		var fields map[string]any
		if err := json.Unmarshal(out, &fields); err != nil {
			t.Fatal(err)
		}
		if got, ok := fields["conversation_id"]; ok != want || (want && got != id) {
			t.Errorf("ConversationID %q encoded as %s", id, out)
		}
	}
}

func TestActionConfigRequestIsRawObject(t *testing.T) {
	const request = `{"tags":["urgent"],"literal":false,"notify":{"roles":["agent"]},"content":"hi"}`
	var a ActionConfig
	if err := json.Unmarshal([]byte(`{"type":"RCHAT_WAKEUP","request":`+request+`}`), &a); err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal([]byte(request), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(a.Request, want) {
		t.Errorf("Request = %v, want %v", a.Request, want)
	}

	out, err := json.Marshal(ActionConfig{Type: ActionRChatWakeup})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(out), "request") {
		t.Errorf("empty request encoded as %s", out)
	}
}
