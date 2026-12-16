package audio

import "sync"

// duckVolume is the per-session level other apps are lowered to on Windows
// while focus-helper plays an alert or speech, so it cuts through music,
// videos and calls. macOS lowers the system output by 6 dB instead and
// compensates its own clip; focus-helper's playback is never quieter.
const duckVolume = 0.20

// audioDucker lowers other audio while one sound is playing and restores it
// afterwards. Implementations are best-effort: a failure must never prevent
// the alert itself from playing.
type audioDucker interface {
	// Begin is called before the player process starts.
	Begin()
	// PlaybackStarted is called right after the player process starts, with
	// its PID, so its own audio session can be excluded and set to maximum.
	PlaybackStarted(pid int)
	// PlaybackGain is a multiplier applied to the clip to compensate for
	// system-volume ducking. 1 means no compensation (per-session ducking).
	PlaybackGain() float64
	// Restore undoes everything Begin/PlaybackStarted changed.
	Restore()
}

type noopDucker struct{}

func (noopDucker) Begin()              {}
func (noopDucker) PlaybackStarted(int) {}
func (noopDucker) PlaybackGain() float64 {
	return 1
}
func (noopDucker) Restore() {}

// makeDucker is a test seam for the platform ducker.
var makeDucker = newAudioDucker

var duckSession struct {
	mu     sync.Mutex
	depth  int
	ducker audioDucker
}

// BeginDucking lowers other audio and keeps it lowered until the matching
// EndDucking. It is reference-counted so a whole action array can share one
// ducking session while still allowing standalone PlaySound calls.
func BeginDucking() {
	duckSession.mu.Lock()
	defer duckSession.mu.Unlock()
	if duckSession.depth > 0 {
		duckSession.depth++
		return
	}
	d := makeDucker()
	duckSession.ducker = d
	duckSession.depth = 1
	d.Begin()
}

// EndDucking restores the previous audio levels when the last holder ends.
func EndDucking() {
	duckSession.mu.Lock()
	if duckSession.depth == 0 {
		duckSession.mu.Unlock()
		return
	}
	duckSession.depth--
	if duckSession.depth > 0 {
		duckSession.mu.Unlock()
		return
	}
	d := duckSession.ducker
	duckSession.ducker = nil
	duckSession.mu.Unlock()
	if d != nil {
		d.Restore()
	}
}

// RestoreDucking force-restores the previous audio levels regardless of
// nesting depth. Used on shutdown so volume can never remain ducked.
func RestoreDucking() {
	duckSession.mu.Lock()
	d := duckSession.ducker
	duckSession.ducker = nil
	duckSession.depth = 0
	duckSession.mu.Unlock()
	if d != nil {
		d.Restore()
	}
}

func activeDucker() audioDucker {
	duckSession.mu.Lock()
	defer duckSession.mu.Unlock()
	if duckSession.depth > 0 {
		return duckSession.ducker
	}
	return nil
}
