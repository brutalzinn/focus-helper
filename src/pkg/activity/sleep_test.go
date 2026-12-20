package activity

import (
	"testing"
	"time"

	"focus-helper/src/pkg/models"
)

// fakeSleep makes the wall clock run ahead of the monotonic clock, as it does
// after macOS wakes from sleep.
func fakeSleep(t *testing.T, d time.Duration) {
	t.Helper()
	original := wallNow
	t.Cleanup(func() { wallNow = original })
	wallNow = func() time.Time { return time.Now().Round(0).Add(d) }
}

func TestIsIdleCountsSystemSleep(t *testing.T) {
	st := newActivityTestState(t, 0)
	st.LastHumanActivityTime = time.Now()
	act := &Activity{appState: st, hyperfocusDetector: NewHyperfocusDetector(st)}

	if act.isIdle() {
		t.Fatal("idle right after human activity")
	}
	fakeSleep(t, 2*time.Hour)
	if !act.isIdle() {
		t.Fatal("two hours of system sleep did not count as idle")
	}
}

func TestIdleTransitionAfterSleepResetsLevel(t *testing.T) {
	st := newActivityTestState(t, 0)
	st.AppConfig.AlertLevels = []models.AlertLevel{
		{Level: "advisory"}, {Level: "caution"}, {Level: "warning"}, {Level: "time_critical"},
	}
	now := time.Now()
	st.LastHumanActivityTime = now
	st.Hyperfocus = &models.HyperfocusState{Level: "time_critical", StartTime: now.Add(-time.Hour)}
	st.SetCurrentAlertIndex(3)
	st.MarkAlertFirstFired(3, now)
	hd := NewHyperfocusDetector(st)

	fakeSleep(t, 3*time.Hour)
	hd.HandleIdleTransition()

	if st.Hyperfocus != nil && st.Hyperfocus.Level == "time_critical" {
		t.Fatal("hyperfocus level not lowered after sleep")
	}
	if got := st.CurrentAlertIndex(); got != -1 {
		t.Fatalf("current alert index = %d, want -1", got)
	}
	if _, fired := st.TriggeredAt(3); fired {
		t.Fatal("trigger state kept after sleep")
	}
}

func TestPingSubjectExpiresAcrossSleep(t *testing.T) {
	PingWithKind("Claude: focus-helper", true)
	t.Cleanup(func() { takePingKind() })

	if got := pingSubject(10 * time.Minute); got == "" {
		t.Fatal("fresh ping subject missing")
	}
	fakeSleep(t, time.Hour)
	if got := pingSubject(10 * time.Minute); got != "" {
		t.Fatalf("ping subject %q survived an hour of sleep", got)
	}
}
