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

func TestStartupSequence_GreetingIsCacheableAndTimeIsSeparate(t *testing.T) {
	texts := map[string]string{
		"hello_prompt": "Good day, %username%. This is the tower.",
		"hello_time":   "Time is %time%.",
	}
	seq := StartupSequence(func(k string) string { return texts[k] })

	var speech []string
	for _, a := range seq {
		if a.Type == models.ActionSpeak {
			speech = append(speech, a.Text)
		}
	}
	if len(speech) != 2 {
		t.Fatalf("want 2 spoken parts (greeting, time), got %d: %q", len(speech), speech)
	}
	if hasVolatile(speech[0]) {
		t.Errorf("greeting %q changes every minute, so goboeing can't cache it", speech[0])
	}
	if speech[1] != texts["hello_time"] {
		t.Errorf("second part = %q, want the time phrase", speech[1])
	}
	if seq[0].Type != models.ActionSound {
		t.Errorf("first action = %s, want the startup SOUND", seq[0].Type)
	}
}
