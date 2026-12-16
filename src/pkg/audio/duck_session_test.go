package audio

import "testing"

type fakeDucker struct {
	begins   int
	restores int
	gain     float64
}

func (f *fakeDucker) Begin()                { f.begins++ }
func (f *fakeDucker) PlaybackStarted(int)   {}
func (f *fakeDucker) PlaybackGain() float64 { return f.gain }
func (f *fakeDucker) Restore()              { f.restores++ }

func TestBeginEndDuckingIsSharedAcrossActionArray(t *testing.T) {
	prev := makeDucker
	fake := &fakeDucker{gain: 2}
	var created int
	makeDucker = func() audioDucker {
		created++
		return fake
	}
	defer func() {
		makeDucker = prev
		// Ensure global state is clean for other tests.
		for duckSession.depth > 0 {
			EndDucking()
		}
	}()

	BeginDucking()
	BeginDucking() // nested/array lifetime
	if created != 1 || fake.begins != 1 {
		t.Fatalf("created=%d begins=%d, want one shared ducker", created, fake.begins)
	}
	if got := activeDucker(); got != fake {
		t.Fatalf("activeDucker = %v, want fake", got)
	}
	EndDucking()
	if fake.restores != 0 {
		t.Fatal("restored too early while another holder remains")
	}
	EndDucking()
	if fake.restores != 1 {
		t.Fatalf("restores = %d, want 1", fake.restores)
	}
	if activeDucker() != nil {
		t.Fatal("activeDucker should be nil after restore")
	}
	EndDucking() // extra end is harmless
	if fake.restores != 1 {
		t.Fatalf("extra EndDucking restored again: %d", fake.restores)
	}
}

func TestRestoreDuckingForceRestores(t *testing.T) {
	prev := makeDucker
	fake := &fakeDucker{gain: 2}
	makeDucker = func() audioDucker { return fake }
	defer func() {
		makeDucker = prev
		RestoreDucking()
	}()

	BeginDucking()
	BeginDucking()
	RestoreDucking()
	if fake.restores != 1 {
		t.Fatalf("restores = %d, want 1", fake.restores)
	}
	if activeDucker() != nil {
		t.Fatal("activeDucker should be cleared")
	}
	EndDucking() // stale end after force restore must not restore again
	if fake.restores != 1 {
		t.Fatalf("stale EndDucking restored again: %d", fake.restores)
	}
}
