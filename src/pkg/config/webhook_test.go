package config

import (
	"os"
	"testing"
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
	t.Setenv("FOCUSHELPER_RCHAT_URL", "https://chatme.rchat.tech")
	t.Setenv("FOCUSHELPER_RCHAT_TOKEN", "secret")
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
				"url": "${FOCUSHELPER_RCHAT_URL:https://chatme.rchat.tech}",
				"headers": {"Authorization": "Bearer ${FOCUSHELPER_RCHAT_TOKEN:}"},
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
	if !action.IsEnabled() || action.URL != "https://chatme.rchat.tech" || action.ChannelID != "ch-1" || action.Target != "Hiperfoco" {
		t.Errorf("action = %+v", action)
	}
	if action.Headers["Authorization"] != "Bearer secret" || action.Metadata["source"] != "focus-helper" {
		t.Errorf("headers/metadata = %+v / %+v", action.Headers, action.Metadata)
	}
}
