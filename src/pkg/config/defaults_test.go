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
	if len(tc.Actions) < 3 {
		t.Fatalf("time_critical actions = %+v, want sound, speech and Magi", tc.Actions)
	}
	if tc.Actions[0].Type != models.ActionSound || tc.Actions[0].SoundFile != "boeing/autopilot_disconnect.mp3" || tc.Actions[0].Volume != 0.4 {
		t.Fatalf("first time_critical action = %+v, want autopilot_disconnect sound at volume 0.4 before speech", tc.Actions[0])
	}
	if tc.Actions[1].Type != models.ActionSpeak {
		t.Fatalf("second time_critical action = %+v, want voice speech after the sound cue", tc.Actions[1])
	}
	if tc.Repeat == nil || tc.Repeat.BackoffFactor != 1.5 || tc.Repeat.MaxInterval.Duration != 15*time.Minute {
		t.Errorf("repeat = %+v, want backoff 1.5 max 15m", tc.Repeat)
	}
	for i, seq := range tc.Repeat.Sequences {
		hasSpeech := false
		for _, a := range seq.Actions {
			hasSpeech = hasSpeech || a.Type == models.ActionSpeak
		}
		if !hasSpeech {
			continue
		}
		if len(seq.Actions) < 2 || seq.Actions[0].Type != models.ActionSound ||
			seq.Actions[0].SoundFile != "boeing/pull-up.mp3" || seq.Actions[0].Volume != 0.4 ||
			seq.Actions[1].Type != models.ActionSpeak {
			t.Errorf("time_critical repeat[%d] = %+v, want pull-up at 0.4 then SPEAK_VOICE", i, seq.Actions)
		}
	}
}

func TestShippedProfilesTimeCriticalAudioOrderAndBackoff(t *testing.T) {
	for _, path := range []string{"../../../profiles.json", "../../../profiles.debug.json"} {
		profiles, err := LoadProfiles(path)
		if err != nil {
			t.Fatal(err)
		}
		for _, profile := range profiles {
			for _, level := range profile.AlertLevels {
				if level.Level == "time_critical" {
					checkTimeCriticalAudio(t, path, level, path != "../../../profiles.debug.json")
					continue
				}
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

func checkTimeCriticalAudio(t *testing.T, where string, level models.AlertLevel, checkCap bool) {
	t.Helper()
	if len(level.Actions) < 2 || level.Actions[0].Type != models.ActionSound ||
		level.Actions[0].SoundFile != "boeing/autopilot_disconnect.mp3" || level.Actions[0].Volume != 0.4 ||
		level.Actions[1].Type != models.ActionSpeak {
		t.Errorf("%s time_critical actions = %+v, want autopilot_disconnect at 0.4 before SPEAK_VOICE", where, level.Actions)
	}
	if level.Repeat == nil || level.Repeat.BackoffFactor != 1.5 || (checkCap && level.Repeat.MaxInterval.Duration != 15*time.Minute) {
		t.Errorf("%s time_critical repeat = %+v, want backoff 1.5 max 15m", where, level.Repeat)
	}
	if level.Repeat != nil {
		for i, seq := range level.Repeat.Sequences {
			hasSpeech := false
			for _, action := range seq.Actions {
				hasSpeech = hasSpeech || action.Type == models.ActionSpeak
			}
			if !hasSpeech {
				continue
			}
			if len(seq.Actions) < 2 || seq.Actions[0].Type != models.ActionSound ||
				seq.Actions[0].SoundFile != "boeing/pull-up.mp3" || seq.Actions[0].Volume != 0.4 {
				t.Errorf("%s time_critical repeat[%d] must play pull-up at 0.4 before speech: %+v", where, i, seq.Actions)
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
