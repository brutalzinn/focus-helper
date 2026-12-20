package activity

import (
	"testing"
	"time"

	"focus-helper/src/pkg/capacity"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/state"
)

func clearPingActivity(t *testing.T) {
	t.Helper()
	ResetPings()
}

func newTimePolicyActivity(tz string) *Activity {
	cfg := &models.Config{
		TimeLocation: tz,
		AlertLevels: []models.AlertLevel{
			{Enabled: true, Level: "advisory", Threshold: models.Duration{Duration: 45 * time.Minute}},
			{Enabled: true, Level: "caution", Threshold: models.Duration{Duration: 75 * time.Minute}},
			{Enabled: true, Level: "warning", Threshold: models.Duration{Duration: 95 * time.Minute}},
			{Enabled: true, Level: "time_critical", Threshold: models.Duration{Duration: 2 * time.Hour}},
		},
	}
	st := state.NewAppState(state.AppStateDependencies{AppConfig: cfg})
	return &Activity{
		appState:           st,
		hyperfocusDetector: NewHyperfocusDetector(st),
		capacitySvc:        capacity.NewService(nil, nil, nil, contextSwitchWindow),
	}
}

func TestTimeOfDayCurfewOverridesDevelopmentFocus(t *testing.T) {
	clearPingActivity(t)
	act := newTimePolicyActivity("UTC")
	act.appState.SetSubject("Claude: laravel-app")

	cases := []struct {
		name  string
		hour  int
		min   int
		usage time.Duration
		want  int
	}{
		{"day below threshold", 10, 0, 10 * time.Minute, -1},
		{"day advisory threshold", 10, 0, 46 * time.Minute, 0},
		{"evening starts warning", 18, 0, time.Minute, 2},
		{"evening late warning", 23, 59, time.Minute, 2},
		{"midnight starts critical", 0, 0, time.Minute, 3},
		{"early morning critical", 5, 59, time.Minute, 3},
		{"daytime resumes normal", 6, 0, time.Minute, -1},
	}
	for _, tc := range cases {
		now := time.Date(2026, 12, 16, tc.hour, tc.min, 0, 0, time.UTC)
		if got := act.determineAlertIndexAt(now, tc.usage); got != tc.want {
			t.Errorf("%s: alert index = %d, want %d", tc.name, got, tc.want)
		}
	}

	act.appState.SetSubject("Browsing/Research")
	evening := time.Date(2026, 12, 16, 20, 0, 0, 0, time.UTC)
	if got := act.determineAlertIndexAt(evening, time.Minute); got != -1 {
		t.Errorf("non-development subject got curfew override: %d", got)
	}
}

func TestTimeOfDayCurfewUsesConfiguredTimeZone(t *testing.T) {
	clearPingActivity(t)
	// 21:30 UTC is 18:30 in Sao Paulo (evening warning window).
	now := time.Date(2026, 12, 16, 21, 30, 0, 0, time.UTC)
	act := newTimePolicyActivity("America/Sao_Paulo")
	act.appState.SetSubject("OpenCode: focus-helper")
	if got := act.determineAlertIndexAt(now, time.Minute); got != 2 {
		t.Fatalf("alert index = %d, want warning 2", got)
	}
}

func TestContextSwitchThreeDistinctDevelopmentSubjectsTriggersAdvisory(t *testing.T) {
	act := newTimePolicyActivity("UTC")
	now := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	act.recordDevelopmentSubject("Claude: project-a", now.Add(-12*time.Minute), false)
	act.recordDevelopmentSubject("OpenCode: project-b", now.Add(-6*time.Minute), false)
	act.recordDevelopmentSubject("Programming", now.Add(-1*time.Minute), false)

	if got := act.determineAlertIndexAt(now, 5*time.Minute); got != 0 {
		t.Fatalf("context switch alert index = %d, want advisory 0", got)
	}

	// Same subject repeated is still one distinct project.
	act.resetDevelopmentSubjects()
	act.recordDevelopmentSubject("Claude: project-a", now.Add(-12*time.Minute), false)
	act.recordDevelopmentSubject("Claude: project-a", now.Add(-5*time.Minute), false)
	act.recordDevelopmentSubject("OpenCode: project-b", now.Add(-1*time.Minute), false)
	if got := act.determineAlertIndexAt(now, 5*time.Minute); got != -1 {
		t.Fatalf("two distinct subjects triggered advisory: %d", got)
	}

	// Older than 15 minutes is outside the rolling window.
	act.recordDevelopmentSubject("Programming", now.Add(-16*time.Minute), false)
	if got := act.determineAlertIndexAt(now, 5*time.Minute); got != -1 {
		t.Fatalf("stale subject triggered advisory: %d", got)
	}
}

func TestContextSwitchOnlyDuringDaytime(t *testing.T) {
	clearPingActivity(t)
	act := newTimePolicyActivity("UTC")
	now := time.Date(2026, 12, 16, 19, 0, 0, 0, time.UTC)
	act.recordDevelopmentSubject("Claude: project-a", now.Add(-10*time.Minute), false)
	act.recordDevelopmentSubject("OpenCode: project-b", now.Add(-5*time.Minute), false)
	act.recordDevelopmentSubject("Programming", now.Add(-1*time.Minute), false)
	if got := act.determineAlertIndexAt(now, 5*time.Minute); got != -1 {
		t.Fatalf("night context switch alerted without development focus: %d", got)
	}
}

func TestActivityDurationAccumulatesAcrossDevelopmentSubjects(t *testing.T) {
	act := newTimePolicyActivity("UTC")
	now := time.Now()
	act.appState.StartUsage(now.Add(-30 * time.Minute))
	act.appState.RecordSubject("Claude: project-a", false)
	act.appState.RecordSubject("OpenCode: project-b", false)
	act.appState.RecordSubject("Programming", false)
	act.recordDevelopmentSubject("Claude: project-a", now.Add(-20*time.Minute), false)
	act.recordDevelopmentSubject("OpenCode: project-b", now.Add(-10*time.Minute), false)
	act.recordDevelopmentSubject("Programming", now.Add(-2*time.Minute), false)

	got := act.appState.UsageDurationAt(now)
	if got < 29*time.Minute || got > 31*time.Minute {
		t.Fatalf("combined activity duration = %v, want continuous ~30m across subjects", got)
	}
}
