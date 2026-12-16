package audio

import (
	"reflect"
	"testing"
)

// Volume changes are applied by the ducking layer around PlaySound (other apps
// are lowered, focus-helper is kept at maximum); the player command itself
// still applies only the clip's own configured volume.
func TestPlayCommand(t *testing.T) {
	cases := []struct {
		goos string
		want []string
	}{
		{"linux", []string{"play", "-q", "a.wav", "vol", "0.50"}},
		// Windows has no sox build with mp3; ffplay (from winget Gyan.FFmpeg) plays both.
		{"windows", []string{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", "-volume", "50", "a.wav"}},
		{"darwin", []string{"/usr/bin/afplay", "-v", "0.50", "a.wav"}},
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

func TestBoostRenderCommand(t *testing.T) {
	got := boostRenderCommand("a.wav", "/tmp/out.wav", 0.5, 9.44)
	want := []string{"ffmpeg", "-y", "-loglevel", "error", "-i", "a.wav", "-af", "volume=4.720,alimiter=limit=0.98", "-c:a", "pcm_s16le", "/tmp/out.wav"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("boostRenderCommand = %q, want %q", got, want)
	}
}

func TestPlayCommandWithGain(t *testing.T) {
	// macOS plays the pre-boosted clip with afplay at unity volume.
	got, err := playCommandWithGain("darwin", "a.wav", "/tmp/out.wav", 0.5, 5)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/usr/bin/afplay", "-v", "1.00", "/tmp/out.wav"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("darwin gain 5: got %q, want %q", got, want)
	}
	// Windows sessions are ducked per app, so no clip boost is needed.
	got, err = playCommandWithGain("windows", "a.wav", "/tmp/out.wav", 0.5, 5)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, []string{"ffplay", "-nodisp", "-autoexit", "-loglevel", "quiet", "-volume", "50", "a.wav"}) {
		t.Errorf("windows gain should be ignored: got %q", got)
	}
}
