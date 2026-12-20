//go:build darwin

package audio

type platformDucker struct {
	fallback macVolumeFallback
}

func newAudioDucker() audioDucker {
	return &platformDucker{}
}

func (d *platformDucker) Begin() {
	d.fallback.start()
}

func (d *platformDucker) PlaybackStarted(pid int) {}

// PlaybackGain compensates for the system output volume ducking so
// focus-helper plays back at the loudness the user had before the alert.
func (d *platformDucker) PlaybackGain() float64 {
	return d.fallback.playbackGain()
}

func (d *platformDucker) Restore() {
	d.fallback.restore()
}
