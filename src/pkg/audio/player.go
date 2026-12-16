package audio

import (
	"sync"
)

var currentAudio struct {
	mu       sync.Mutex
	stopChan chan any
	done     chan struct{}
}

func PlaySound(filePath string, volume float64) error {
	stopChan := make(chan any)
	done := make(chan struct{})

	currentAudio.mu.Lock()
	prevStop := currentAudio.stopChan
	prevDone := currentAudio.done
	if prevStop != nil {
		close(prevStop)
	}
	currentAudio.stopChan = stopChan
	currentAudio.done = done
	currentAudio.mu.Unlock()

	// Let the stopped playback restore audio before this one uses the shared
	// ducking session again.
	if prevDone != nil {
		<-prevDone
	}

	ducker := activeDucker()
	if ducker == nil {
		BeginDucking()
		ducker = activeDucker()
		defer EndDucking()
	}
	err := playFile(filePath, volume, stopChan, ducker)

	currentAudio.mu.Lock()
	if currentAudio.stopChan == stopChan {
		currentAudio.stopChan = nil
	}
	if currentAudio.done == done {
		currentAudio.done = nil
	}
	currentAudio.mu.Unlock()
	close(done)
	return err
}

func StopCurrentSound() {
	currentAudio.mu.Lock()
	defer currentAudio.mu.Unlock()
	if currentAudio.stopChan != nil {
		close(currentAudio.stopChan)
		currentAudio.stopChan = nil
	}
}
