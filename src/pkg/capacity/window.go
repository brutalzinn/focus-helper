// Package capacity tracks context-switch fatigue, cooldown windows, and the
// daily capacity mode (normal/reduced/crisis). It holds no HTTP/MCP
// dependencies so both transport adapters can call the same logic.
package capacity

import "time"

// ContextEvent is one human or passive ping tagged with a repo/task key.
type ContextEvent struct {
	Key  string
	Tier string // "human" | "passive"
	At   time.Time
}

// Window holds a pruned ring of recent ContextEvents. Evaluate's result is
// cached until either a new event is recorded or wall-clock time passes the
// oldest event's expiry, since neither changes between those points.
type Window struct {
	Size   time.Duration
	events []ContextEvent

	cacheValid bool
	cacheUntil time.Time
	cached     Evaluation
}

// NewWindow builds a Window that keeps events within size of "now".
func NewWindow(size time.Duration) *Window {
	return &Window{Size: size}
}

// Record appends ev and prunes anything older than Size relative to ev.At.
func (w *Window) Record(ev ContextEvent) {
	w.events = append(w.events, ev)
	w.prune(ev.At)
	w.cacheValid = false
}

// Reset discards all recorded events, e.g. when a fresh focus session starts.
func (w *Window) Reset() {
	w.events = nil
	w.cacheValid = false
}

// prune drops events older than Size relative to now. It does not assume
// events are time-ordered: RecordContextEvent can be called with a backdated
// At (tests rely on this), so insertion order and chronological order can
// differ.
func (w *Window) prune(now time.Time) {
	cutoff := now.Add(-w.Size)
	kept := w.events[:0]
	for _, ev := range w.events {
		if ev.At.After(cutoff) {
			kept = append(kept, ev)
		}
	}
	w.events = kept
}

// oldestExpiry is the earliest time at which pruning could remove an event,
// i.e. the next moment Evaluate's cached result could become stale.
func (w *Window) oldestExpiry() time.Time {
	oldest := w.events[0].At
	for _, ev := range w.events[1:] {
		if ev.At.Before(oldest) {
			oldest = ev.At
		}
	}
	return oldest.Add(w.Size)
}

// Evaluation summarizes the current window at evaluation time.
type Evaluation struct {
	DistinctContexts  int
	PassiveRatio      float64
	FatigueMultiplier float64
}

const (
	fatigueFreeContexts  = 2
	fatigueStepPerExtra  = 0.25
	fatigueMultiplierCap = 2.0
)

// Evaluate prunes against now and returns the current window evaluation,
// reusing the cached result when nothing could have changed it.
func (w *Window) Evaluate(now time.Time) Evaluation {
	if w.cacheValid && now.Before(w.cacheUntil) {
		return w.cached
	}
	w.prune(now)

	distinctKeys := make(map[string]struct{})
	var human, passive int
	for _, ev := range w.events {
		distinctKeys[ev.Key] = struct{}{}
		if ev.Tier == "passive" {
			passive++
		} else {
			human++
		}
	}

	distinct := len(distinctKeys)
	multiplier := FatigueMultiplier(distinct)

	var ratio float64
	if total := human + passive; total > 0 {
		ratio = float64(passive) / float64(total)
	}

	w.cached = Evaluation{
		DistinctContexts:  distinct,
		PassiveRatio:      ratio,
		FatigueMultiplier: multiplier,
	}
	w.cacheValid = true
	if len(w.events) > 0 {
		w.cacheUntil = w.oldestExpiry()
	} else {
		w.cacheUntil = now.Add(w.Size)
	}
	return w.cached
}

// FatigueMultiplier grows linearly past fatigueFreeContexts distinct contexts,
// capped at fatigueMultiplierCap.
func FatigueMultiplier(distinctContexts int) float64 {
	if distinctContexts <= fatigueFreeContexts {
		return 1.0
	}
	multiplier := 1.0 + fatigueStepPerExtra*float64(distinctContexts-fatigueFreeContexts)
	if multiplier > fatigueMultiplierCap {
		return fatigueMultiplierCap
	}
	return multiplier
}
