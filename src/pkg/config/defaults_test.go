package config

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"focus-helper/src/pkg/models"
)

// The built-in defaults must match the shipped profiles.json alert levels.
func TestDefaultAlertLevelsMatchProfilesJSON(t *testing.T) {
	profiles, err := LoadProfiles("../../../profiles.json")
	if err != nil {
		t.Fatal(err)
	}
	want := profiles[0].AlertLevels
	got := DefaultProfile().AlertLevels
	if !reflect.DeepEqual(got, want) {
		t.Errorf("default alert levels differ from profiles.json\n got: %+v\nwant: %+v", got, want)
	}
}

func TestTimeCriticalSensoryAudioAndBackoffDefaults(t *testing.T) {
	profile := DefaultProfile()
	var tc *models.AlertLevel
	for i := range profile.AlertLevels {
		if profile.AlertLevels[i].Level == "time_critical" {
			tc = &profile.AlertLevels[i]
		}
	}
	if tc == nil {
		t.Fatal("time_critical level missing")
	}
	if len(tc.Actions) < 2 || tc.Actions[0].Type != models.ActionSpeak {
		t.Fatalf("first time_critical action = %+v, want voice speech first", tc.Actions)
	}
	if tc.Repeat == nil || tc.Repeat.BackoffFactor != 1.5 || tc.Repeat.MaxInterval.Duration != 15*time.Minute {
		t.Errorf("repeat = %+v, want backoff 1.5 max 15m", tc.Repeat)
	}
}

func TestShippedProfilesUseOnlyVoiceSpeechForAudio(t *testing.T) {
	for _, path := range []string{"../../../profiles.json", "../../../profiles.debug.json"} {
		profiles, err := LoadProfiles(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, profile := range profiles {
			for _, level := range profile.AlertLevels {
				checkVoiceOnlyActions(t, path+" "+level.Level, level.Actions)
				if level.Repeat != nil {
					for i, seq := range level.Repeat.Sequences {
						checkVoiceOnlyActions(t, fmt.Sprintf("%s %s repeat[%d]", path, level.Level, i), seq.Actions)
					}
				}
			}
		}
	}
}

func checkVoiceOnlyActions(t *testing.T, where string, actions []models.ActionConfig) {
	t.Helper()
	for _, action := range actions {
		if action.Type == models.ActionSound || action.Type == models.ActionYoutubeAudio {
			t.Errorf("%s contains non-voice audio action %s", where, action.Type)
		}
	}
}
