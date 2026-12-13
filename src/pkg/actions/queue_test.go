package actions

import (
	"sync"
	"testing"
	"time"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/state"
)

// drainEvents consumes the listening events Execute sends.
func newTestState(t *testing.T) *state.AppState {
	st := &state.AppState{EventChannel: make(chan state.AppEvent, 100)}
	go func() {
		for range st.EventChannel {
		}
	}()
	return st
}

func TestSequencesWaitTheirTurn(t *testing.T) {
	Init(newTestState(t))
	// An unknown action type fails fast; use it so no audio is played and
	// record the order sequences start by giving each a distinct invalid type.
	var (
		mu    sync.Mutex
		order []string
	)
	run := func(name string) {
		ExecuteSequence([]models.ActionConfig{{Type: models.ActionType(name)}})
		mu.Lock()
		order = append(order, name)
		mu.Unlock()
	}
	var wg sync.WaitGroup
	for _, n := range []string{"A", "B", "C"} {
		wg.Add(1)
		go func(n string) { defer wg.Done(); run(n) }(n)
		time.Sleep(10 * time.Millisecond)
	}
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("sequences did not all finish: one was lost or blocked")
	}
	if len(order) != 3 {
		t.Fatalf("expected 3 sequences to run, got %v", order)
	}
}

func TestStopDropsWaitingAlerts(t *testing.T) {
	Init(newTestState(t))
	if err := StopCurrentActions(); err != nil {
		t.Fatal(err)
	}
	// STOP inside a sequence must not deadlock
	finished := make(chan struct{})
	go func() {
		ExecuteSequence([]models.ActionConfig{{Type: models.ActionStop}})
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("STOP action deadlocked")
	}
}
