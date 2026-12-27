package models

import (
	"encoding/json"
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
