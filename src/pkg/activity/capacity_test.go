package activity

import (
	"path/filepath"
	"testing"
	"time"

	"focus-helper/src/pkg/capacity"
)

func newCapacityTestService(t *testing.T, act *Activity) *capacity.Service {
	t.Helper()
	store := capacity.NewStore(filepath.Join(t.TempDir(), "runtime-state.json"))
	app := &capacity.AppState{ResetAlertStateFn: act.appState.ResetAlertState}
	return capacity.NewService(app, store, capacity.NewNotifier(""), 15*time.Minute)
}

// With 3+ distinct repo/task contexts in the window, the fatigue multiplier
// should shorten time-to-tier: 45m usage normally stays below the 60m
// advisory threshold, but at >=3 distinct contexts (1.25x) it crosses it.
func TestContextSwitchFatigueShortensTimeToTier(t *testing.T) {
	clearPingActivity(t)
	act := newTimePolicyActivity("UTC")
	act.appState.SetSubject("Browsing/Research") // avoid the curfew/context-switch override paths
	svc := newCapacityTestService(t, act)
	act.SetCapacityService(svc, 10*time.Minute)

	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	usage := 40 * time.Minute // below the 45m advisory threshold at multiplier 1.0

	if got := act.determineAlertIndexAt(now, usage); got != -1 {
		t.Fatalf("expected no tier below threshold at multiplier 1.0, got %d", got)
	}

	svc.RecordContextEvent("repoA", "human", now.Add(-10*time.Minute))
	svc.RecordContextEvent("repoB", "human", now.Add(-5*time.Minute))
	svc.RecordContextEvent("repoC", "human", now.Add(-1*time.Minute))

	// 40m * 1.25 = 50m, past the 45m advisory threshold.
	if got := act.determineAlertIndexAt(now, usage); got != 0 {
		t.Fatalf("expected fatigue multiplier to cross advisory threshold, got %d", got)
	}
}

func TestEvaluateWindowResetsAlertStateAfterQuietPeriod(t *testing.T) {
	clearPingActivity(t)
	act := newTimePolicyActivity("UTC")
	svc := newCapacityTestService(t, act)
	act.SetCapacityService(svc, 10*time.Minute)

	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	svc.RecordContextEvent("repoA", "human", base)

	act.appState.MarkAlertFirstFired(1, base)
	if act.appState.RepeatCount(1) != 0 {
		t.Fatalf("sanity check failed")
	}
	act.appState.MarkAlertRepeat(1, base.Add(time.Minute))
	if act.appState.RepeatCount(1) != 1 {
		t.Fatalf("expected repeat count 1 before quiet reset")
	}

	// Still within the quiet window: repeat count untouched.
	act.determineAlertIndexAt(base.Add(5*time.Minute), time.Minute)
	if act.appState.RepeatCount(1) != 1 {
		t.Fatalf("expected no reset before quiet window elapses")
	}

	// Past the quiet window: alert state resets.
	act.determineAlertIndexAt(base.Add(11*time.Minute), time.Minute)
	if act.appState.RepeatCount(1) != 0 {
		t.Fatalf("expected repeat count reset to 0 after quiet window, got %d", act.appState.RepeatCount(1))
	}
}
