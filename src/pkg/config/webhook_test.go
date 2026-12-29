package config

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"focus-helper/src/pkg/models"
)

func TestProcessEnvVars_FloatFields(t *testing.T) {
	tests := []struct {
		name     string
		input    string
		envVars  map[string]string
		expected string
	}{
		{
			name:     "float default stays a JSON number",
			input:    `"volume": "${FOCUSHELPER_SPEECH_VOLUME:0.8}"`,
			expected: `"volume": 0.8`,
		},
		{
			name:     "float from env",
			input:    `"rate": "${FOCUSHELPER_RATE:1.0}"`,
			envVars:  map[string]string{"FOCUSHELPER_RATE": "0.9"},
			expected: `"rate": 0.9`,
		},
		{
			name:     "empty embedded value stays inside the quoted string",
			input:    `"Authorization": "Bearer ${FOCUSHELPER_TOKEN:}"`,
			expected: `"Authorization": "Bearer "`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			for key, value := range tt.envVars {
				t.Setenv(key, value)
			}
			if got := processEnvVars(tt.input); got != tt.expected {
				t.Errorf("processEnvVars() = %q, want %q", got, tt.expected)
			}
		})
	}
}

func TestLoadProfilesRChatWebhookEnv(t *testing.T) {
	t.Setenv("FOCUSHELPER_RCHAT_ENABLED", "true")
	t.Setenv("FOCUSHELPER_RCHAT_WEBHOOK_URL", "https://rchat.example/hook")
	t.Setenv("FOCUSHELPER_RCHAT_TOKEN", "secret")

	tempFile := createTempProfilesFile(t, `[
		{
			"name": "test",
			"alert_levels": [{
				"level": "time_critical",
				"threshold": "1s",
				"actions": [{
					"type": "RCHAT_WEBHOOK",
					"enabled": "${FOCUSHELPER_RCHAT_ENABLED:false}",
					"url": "${FOCUSHELPER_RCHAT_WEBHOOK_URL:}",
					"headers": {"Authorization": "Bearer ${FOCUSHELPER_RCHAT_TOKEN:}"}
				}]
			}]
		}
	]`)
	defer os.Remove(tempFile)

	profiles, err := LoadProfiles(tempFile)
	if err != nil {
		t.Fatal(err)
	}
	action := profiles[0].AlertLevels[0].Actions[0]
	if !action.IsEnabled() {
		t.Error("webhook should be enabled from env")
	}
	if action.URL != "https://rchat.example/hook" {
		t.Errorf("url = %q", action.URL)
	}
	if got := action.Headers["Authorization"]; got != "Bearer secret" {
		t.Errorf("Authorization = %q", got)
	}
}

func TestLoadProfilesRChatWakeupEnv(t *testing.T) {
	t.Setenv("FOCUSHELPER_RCHAT_ENABLED", "true")
	t.Setenv("FOCUSHELPER_RCHAT_CHANNEL", "ch-1")
	t.Setenv("FOCUSHELPER_RCHAT_TARGET", "Hiperfoco")

	tempFile := createTempProfilesFile(t, `[{
		"name": "test",
		"alert_levels": [{
			"level": "time_critical",
			"threshold": "1s",
			"actions": [{
				"type": "RCHAT_WAKEUP",
				"enabled": "${FOCUSHELPER_RCHAT_ENABLED:false}",
				"channel_id": "${FOCUSHELPER_RCHAT_CHANNEL:}",
				"source_name": "focus-helper",
				"target": "${FOCUSHELPER_RCHAT_TARGET:}",
				"text": "hi",
				"metadata": {"source": "focus-helper"}
			}]
		}]
	}]`)
	defer os.Remove(tempFile)

	profiles, err := LoadProfiles(tempFile)
	if err != nil {
		t.Fatal(err)
	}
	action := profiles[0].AlertLevels[0].Actions[0]
	if !action.IsEnabled() || action.ChannelID != "ch-1" || action.Target != "Hiperfoco" {
		t.Errorf("action = %+v", action)
	}
	if action.Metadata["source"] != "focus-helper" {
		t.Errorf("metadata = %+v", action.Metadata)
	}
}

func TestShippedRChatWakeupConversationEnv(t *testing.T) {
	for _, id := range []string{"", "conv-9"} {
		t.Setenv("FOCUSHELPER_RCHAT_CONVERSATION", id)
		for _, path := range []string{"../../../profiles.json", "../../../profiles.debug.json"} {
			profiles, err := LoadProfiles(path)
			if err != nil {
				t.Fatal(err)
			}
			found := false
			for _, profile := range profiles {
				for _, level := range profile.AlertLevels {
					if level.Repeat == nil {
						continue
					}
					for _, sequence := range level.Repeat.Sequences {
						for _, action := range sequence.Actions {
							if action.Type != models.ActionRChatWakeup {
								continue
							}
							found = true
							if action.ConversationID != id {
								t.Errorf("%s: conversation_id = %q, want %q", path, action.ConversationID, id)
							}
						}
					}
				}
			}
			if !found {
				t.Errorf("%s: no RCHAT_WAKEUP action", path)
			}
		}
	}
}

func TestLoadProfilesRChatWakeupRequest(t *testing.T) {
	t.Setenv("FOCUSHELPER_RCHAT_CONVERSATION", "conv-9")

	tempFile := createTempProfilesFile(t, `[{
		"name": "test",
		"alert_levels": [{
			"level": "time_critical",
			"threshold": "1s",
			"actions": [{
				"type": "RCHAT_WAKEUP",
				"request": {
					"conversation_id": "${FOCUSHELPER_RCHAT_CONVERSATION:}",
					"content": "/wakeup %level% @Paciente",
					"notify": {"roles": ["agent"]}
				}
			}]
		}]
	}]`)
	defer os.Remove(tempFile)

	profiles, err := LoadProfiles(tempFile)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{
		"conversation_id": "conv-9",
		"content":         "/wakeup %level% @Paciente",
		"notify":          map[string]any{"roles": []any{"agent"}},
	}
	if got := profiles[0].AlertLevels[0].Actions[0].Request; !reflect.DeepEqual(got, want) {
		t.Errorf("request = %v, want %v", got, want)
	}
}

func TestProfilesSchemaHasRChatWakeupRequest(t *testing.T) {
	raw, err := os.ReadFile("../../../profiles.schema.json")
	if err != nil {
		t.Fatal(err)
	}
	var schema struct {
		Defs struct {
			Action struct {
				Properties map[string]map[string]any `json:"properties"`
			} `json:"action"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		t.Fatal(err)
	}
	if got := schema.Defs.Action.Properties["request"]["type"]; got != "object" {
		t.Errorf("request type = %v, want object", got)
	}
}

// The RChat URL and token come from the OAuth plugin connection, never from a
// profile.
func TestShippedRChatWakeupCarriesNoURLOrToken(t *testing.T) {
	for _, path := range []string{"../../../profiles.json", "../../../profiles.debug.json"} {
		profiles, err := LoadProfiles(path)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, profile := range profiles {
			for _, level := range profile.AlertLevels {
				sequences := [][]models.ActionConfig{level.Actions}
				if level.Repeat != nil {
					for _, sequence := range level.Repeat.Sequences {
						sequences = append(sequences, sequence.Actions)
					}
				}
				for _, sequence := range sequences {
					for _, action := range sequence {
						if action.Type != models.ActionRChatWakeup {
							continue
						}
						found = true
						if action.URL != "" || len(action.Headers) != 0 {
							t.Errorf("%s: RCHAT_WAKEUP url = %q, headers = %v, want none", path, action.URL, action.Headers)
						}
					}
				}
			}
		}
		if !found {
			t.Errorf("%s: no RCHAT_WAKEUP action", path)
		}
	}
}
