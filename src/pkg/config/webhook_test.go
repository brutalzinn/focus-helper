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
