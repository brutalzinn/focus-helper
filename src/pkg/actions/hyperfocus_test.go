package actions

import (
	"strings"
	"testing"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/speech"
)

func TestHyperfocusWarningSequence_OnlyVoiceSpeaksWarningThenTime(t *testing.T) {
	seq := HyperfocusWarningSequence(speech.Text)

	if len(seq) != 2 {
		t.Fatalf("want 2 SPEAK actions (warning, time), got %d", len(seq))
	}
	for i, action := range seq {
		if action.Type != models.ActionSpeak {
			t.Errorf("action %d = %s, want only SPEAK_VOICE audio", i, action.Type)
		}
	}
	if !strings.Contains(strings.ToLower(seq[0].Text), "windshear ahead") ||
		!strings.Contains(strings.ToLower(seq[0].Text), "autopilot on") {
		t.Errorf("warning text = %q, want windshear ahead and autopilot on", seq[0].Text)
	}
	if hasVolatile(seq[0].Text) {
		t.Errorf("warning %q changes every minute, so goboeing can't cache it", seq[0].Text)
	}
	if !strings.Contains(seq[1].Text, "%time%") {
		t.Errorf("time text = %q, want current time variable", seq[1].Text)
	}
}
