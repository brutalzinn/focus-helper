package state

import (
	"testing"
	"time"

	"focus-helper/src/pkg/models"
)

func TestUsageDurationExcludesPassiveStretches(t *testing.T) {
	weight := 0.0
	st := NewAppState(AppStateDependencies{
		AppConfig: &models.Config{
			PassiveActivity: models.PassiveActivityConfig{UsageWeight: &weight},
		},
	})
	now := time.Now()
	start := now.Add(-10 * time.Minute)
	st.StartUsage(start)
	st.RecordUsageActivity(start.Add(time.Minute), true)

	if got := st.UsageDurationAt(now); got != time.Minute {
		t.Errorf("usage = %v, want 1m (only the human minute)", got)
	}
}

func TestUsageDurationWeightsPassiveStretches(t *testing.T) {
	weight := 0.5
	st := NewAppState(AppStateDependencies{
		AppConfig: &models.Config{
			PassiveActivity: models.PassiveActivityConfig{UsageWeight: &weight},
		},
	})
	now := time.Now()
	start := now.Add(-10 * time.Minute)
	st.StartUsage(start)
	st.RecordUsageActivity(start.Add(time.Minute), true)

	// 1 human minute + half of the 9 passive minutes
	if got := st.UsageDurationAt(now); got != 5*time.Minute+30*time.Second {
		t.Errorf("usage = %v, want 5m30s", got)
	}
}

func TestHumanActivityClosesPassiveStretch(t *testing.T) {
	weight := 0.0
	st := NewAppState(AppStateDependencies{
		AppConfig: &models.Config{
			PassiveActivity: models.PassiveActivityConfig{UsageWeight: &weight},
		},
	})
	now := time.Now()
	start := now.Add(-10 * time.Minute)
	st.StartUsage(start)
	st.RecordUsageActivity(start.Add(time.Minute), true)
	st.RecordUsageActivity(start.Add(5*time.Minute), false)

	if got := st.UsageDurationAt(now); got != 6*time.Minute {
		t.Errorf("usage = %v, want 6m", got)
	}
}

func TestUsageDurationExcludesSensoryCheckPause(t *testing.T) {
	st := NewAppState(AppStateDependencies{AppConfig: &models.Config{}})
	now := time.Now()
	start := now.Add(-10 * time.Minute)
	st.StartUsage(start)
	st.StartSensoryPause(start.Add(2 * time.Minute))
	st.StopSensoryPause(start.Add(5 * time.Minute))

	if got := st.UsageDurationAt(now); got != 7*time.Minute {
		t.Errorf("usage = %v, want 7m", got)
	}
}

func TestUsageDurationFrozenWhileSensoryCheckActive(t *testing.T) {
	st := NewAppState(AppStateDependencies{AppConfig: &models.Config{}})
	now := time.Now()
	start := now.Add(-10 * time.Minute)
	st.StartUsage(start)
	st.StartSensoryPause(start.Add(4 * time.Minute))

	if got := st.UsageDurationAt(now); got != 4*time.Minute {
		t.Errorf("usage while paused = %v, want 4m", got)
	}
	if !st.SensoryPauseActive() {
		t.Error("SensoryPauseActive = false, want true")
	}
	st.StopSensoryPause(now)
	if st.SensoryPauseActive() {
		t.Error("SensoryPauseActive = true after stop, want false")
	}
}

func TestSubjectsAreCountedSeparately(t *testing.T) {
	st := NewAppState(AppStateDependencies{AppConfig: &models.Config{}})
	st.RecordSubject("Programming", false)
	st.RecordSubject("Claude: qa-runner", true)

	active, passive, current := st.SubjectSnapshot()
	if active["Programming"] != 1 || len(active) != 1 {
		t.Errorf("active = %v", active)
	}
	if passive["Claude: qa-runner"] != 1 || len(passive) != 1 {
		t.Errorf("passive = %v", passive)
	}
	if current != "Claude: qa-runner" {
		t.Errorf("current = %q", current)
	}
}
