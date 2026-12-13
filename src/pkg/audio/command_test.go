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
		{"windows", []string{"play", "-q", "a.wav", "vol", "0.50"}},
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
	if _, err := playCommand("plan9", "a.wav", 1); err == nil {
		t.Error("expected error for unsupported OS")
	}
}
