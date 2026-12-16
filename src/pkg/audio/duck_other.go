//go:build !windows && !darwin

package audio

func newAudioDucker() audioDucker {
	return noopDucker{}
}
