package capacity

import (
	"path/filepath"
	"testing"
	"time"
)

func newTestService(t *testing.T, app *AppState) (*Service, *Store) {
	t.Helper()
	store := NewStore(filepath.Join(t.TempDir(), "runtime-state.json"))
	return NewService(app, store, NewNotifier(""), 15*time.Minute), store
}

func TestSetCapacityModePersists(t *testing.T) {
	svc, store := newTestService(t, nil)

	got, err := svc.SetCapacityMode(ModeReduced, "low sleep", nil)
	if err != nil {
		t.Fatalf("SetCapacityMode: %v", err)
	}
	if got.Mode != ModeReduced || got.Reason != "low sleep" {
		t.Errorf("unexpected mode state: %+v", got)
	}

	persisted := store.Load()
	if persisted.Mode != ModeReduced {
		t.Errorf("mode not persisted, got %v", persisted.Mode)
	}
}

func TestSetCapacityModeRejectsInvalid(t *testing.T) {
	svc, _ := newTestService(t, nil)
	if _, err := svc.SetCapacityMode(Mode("bogus"), "", nil); err == nil {
		t.Error("expected error for invalid mode")
	}
}

func TestSetCapacityModeTTLExpiresBackToNormal(t *testing.T) {
	svc, _ := newTestService(t, nil)
	ttl := 10 * time.Millisecond
	if _, err := svc.SetCapacityMode(ModeReduced, "nap", &ttl); err != nil {
		t.Fatalf("SetCapacityMode: %v", err)
	}
	time.Sleep(30 * time.Millisecond)

	status := svc.GetStatus()
	if status.Mode.Mode != ModeNormal {
		t.Errorf("expected TTL expiry to revert to normal, got %v", status.Mode.Mode)
	}
}

func TestAckCooldownResetsAlertState(t *testing.T) {
	resetCalled := false
	app := &AppState{ResetAlertStateFn: func() { resetCalled = true }}
	svc, _ := newTestService(t, app)

	got := svc.AckCooldown("human", "told it to stop")
	if !got.Acked || got.AckSource != "human" {
		t.Errorf("unexpected cooldown state: %+v", got)
	}
	if !resetCalled {
		t.Error("expected AckCooldown to reset alert state")
	}
}

func TestEvaluateWindowResetsAfterQuietPeriod(t *testing.T) {
	resetCount := 0
	app := &AppState{ResetAlertStateFn: func() { resetCount++ }}
	svc, _ := newTestService(t, app)

	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)
	svc.RecordContextEvent("repoA", "human", base)

	quiet := 10 * time.Minute
	// Not yet quiet long enough.
	svc.EvaluateWindow(base.Add(5*time.Minute), quiet)
	if resetCount != 0 {
		t.Fatalf("expected no reset before quiet window elapses, got %d resets", resetCount)
	}

	// Quiet window elapsed.
	svc.EvaluateWindow(base.Add(11*time.Minute), quiet)
	if resetCount != 1 {
		t.Fatalf("expected exactly one reset once quiet, got %d", resetCount)
	}

	// Calling again while still quiet should not reset a second time.
	svc.EvaluateWindow(base.Add(20*time.Minute), quiet)
	if resetCount != 1 {
		t.Fatalf("expected reset to fire only once per quiet period, got %d", resetCount)
	}
}

func TestRecordContextEventMultiRepoFatigue(t *testing.T) {
	svc, _ := newTestService(t, nil)
	base := time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC)

	svc.RecordContextEvent("repoA", "human", base)
	svc.RecordContextEvent("repoB", "human", base.Add(1*time.Minute))
	eval := svc.RecordContextEvent("repoC", "passive", base.Add(2*time.Minute))

	if eval.DistinctContexts != 3 {
		t.Errorf("expected 3 distinct contexts, got %d", eval.DistinctContexts)
	}
	if eval.FatigueMultiplier != 1.25 {
		t.Errorf("expected fatigue multiplier 1.25, got %v", eval.FatigueMultiplier)
	}
}
