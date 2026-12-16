package actions

import (
	"strings"
	"testing"

	"focus-helper/src/pkg/models"
)

// Text that changes every minute can never come from goboeing's cache.
var volatileVars = []string{"%time%", "%date%", "%activity_duration%"}

func hasVolatile(s string) bool {
	for _, v := range volatileVars {
		if strings.Contains(s, v) {
			return true
		}
	}
	return false
}

func TestStartupSequence_OnlyVoiceGreetingThenTime(t *testing.T) {
	texts := map[string]string{
		"hello_prompt": "Good day, %username%. This is the tower.",
		"hello_time":   "Time is %time%.",
	}
	seq := StartupSequence(func(k string) string { return texts[k] })

	if len(seq) != 2 {
		t.Fatalf("want 2 SPEAK actions (greeting, time), got %d: %+v", len(seq), seq)
	}
	for i, action := range seq {
		if action.Type != models.ActionSpeak {
			t.Errorf("action %d = %s, want only SPEAK_VOICE audio", i, action.Type)
		}
	}
	if hasVolatile(seq[0].Text) {
		t.Errorf("greeting %q changes every minute, so goboeing can't cache it", seq[0].Text)
	}
	if seq[1].Text != texts["hello_time"] {
		t.Errorf("second part = %q, want the time phrase", seq[1].Text)
	}
}
