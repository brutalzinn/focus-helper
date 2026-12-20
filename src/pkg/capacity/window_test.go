package capacity

import (
	"testing"
	"time"
)

func TestFatigueMultiplier(t *testing.T) {
	cases := []struct {
		distinct int
		want     float64
	}{
		{0, 1.0},
		{1, 1.0},
		{2, 1.0},
		{3, 1.25},
		{4, 1.5},
		{5, 1.75},
		{6, 2.0},
		{10, 2.0}, // capped
	}
	for _, c := range cases {
		if got := FatigueMultiplier(c.distinct); got != c.want {
			t.Errorf("FatigueMultiplier(%d) = %v, want %v", c.distinct, got, c.want)
		}
	}
}

func TestWindowPrunesOldEvents(t *testing.T) {
	w := NewWindow(15 * time.Minute)
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	w.Record(ContextEvent{Key: "repoA", Tier: "human", At: base})
	w.Record(ContextEvent{Key: "repoB", Tier: "human", At: base.Add(5 * time.Minute)})

	eval := w.Evaluate(base.Add(20 * time.Minute)) // both events now outside the 15m window
	if eval.DistinctContexts != 0 {
		t.Errorf("expected stale events pruned, got %d distinct contexts", eval.DistinctContexts)
	}
}

func TestWindowPrunesOutOfOrderBackdatedEvents(t *testing.T) {
	w := NewWindow(15 * time.Minute)
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	// Recorded in insertion order newest-to-oldest; prune must not assume the
	// slice is time-sorted.
	w.Record(ContextEvent{Key: "repoA", Tier: "human", At: base.Add(-12 * time.Minute)})
	w.Record(ContextEvent{Key: "repoA", Tier: "human", At: base.Add(-5 * time.Minute)})
	w.Record(ContextEvent{Key: "repoB", Tier: "human", At: base.Add(-1 * time.Minute)})
	w.Record(ContextEvent{Key: "repoC", Tier: "human", At: base.Add(-16 * time.Minute)}) // already stale on arrival

	eval := w.Evaluate(base)
	if eval.DistinctContexts != 2 {
		t.Fatalf("expected the stale backdated event pruned (2 distinct contexts), got %d", eval.DistinctContexts)
	}
}

func TestWindowDistinctContextsAndRatio(t *testing.T) {
	w := NewWindow(15 * time.Minute)
	base := time.Date(2026, 1, 1, 10, 0, 0, 0, time.UTC)

	w.Record(ContextEvent{Key: "repoA", Tier: "human", At: base})
	w.Record(ContextEvent{Key: "repoB", Tier: "human", At: base.Add(1 * time.Minute)})
	w.Record(ContextEvent{Key: "repoC", Tier: "passive", At: base.Add(2 * time.Minute)})
	w.Record(ContextEvent{Key: "repoA", Tier: "passive", At: base.Add(3 * time.Minute)})

	eval := w.Evaluate(base.Add(4 * time.Minute))
	if eval.DistinctContexts != 3 {
		t.Errorf("expected 3 distinct contexts, got %d", eval.DistinctContexts)
	}
	if eval.FatigueMultiplier != 1.25 {
		t.Errorf("expected fatigue multiplier 1.25 for 3 distinct contexts, got %v", eval.FatigueMultiplier)
	}
	wantRatio := 0.5 // 2 passive / 4 total
	if eval.PassiveRatio != wantRatio {
		t.Errorf("expected passive ratio %v, got %v", wantRatio, eval.PassiveRatio)
	}
}
