//go:build windows && !amd64

package audio

// Per-session WASAPI ducking is implemented for windows/amd64. Other Windows
// architectures keep the old behavior and still play alerts normally.
func newAudioDucker() audioDucker {
	return noopDucker{}
}
