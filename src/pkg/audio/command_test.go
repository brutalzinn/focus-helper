package audio

import (
	"reflect"
	"testing"
)

// Alerts must never change the system volume (it stays where the user put it,
// e.g. 100%); only the clip's own volume is applied.
func TestPlayCommand(t *testing.T) {
	cases := []struct {
		goos string
		want []string
	}{
		{"linux", []string{"play", "-q", "a.wav", "vol", "0.50"}},
		// Windows has no sox build with mp3; ffplay (from winget Gyan.FFmpeg) plays both.
		{"windows", []string{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", "-volume", "50", "a.wav"}},
		{"darwin", []string{"afplay", "-v", "0.50", "a.wav"}},
	}
	for _, c := range cases {
		got, err := playCommand(c.goos, "a.wav", 0.5)
		if err != nil {
			t.Fatalf("%s: %v", c.goos, err)
		}
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("%s: got %q, want %q", c.goos, got, c.want)
		}
	}
	// ffplay volume tops out at 100
	if got, _ := playCommand("windows", "a.wav", 2.0); got[6] != "100" {
		t.Errorf("windows volume 2.0 -> %q, want 100", got[6])
	}
	if _, err := playCommand("plan9", "a.wav", 1); err == nil {
		t.Error("expected error for unsupported OS")
	}
}
