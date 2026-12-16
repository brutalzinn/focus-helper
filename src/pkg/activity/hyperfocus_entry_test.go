package activity

import (
	"strings"
	"testing"
	"time"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/state"
)

func TestHyperfocusEntryWarningFiresOnceAtMinDuration(t *testing.T) {
	st := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			HyperfocusMinDuration: models.Duration{Duration: 20 * time.Minute},
		},
	})
	hd := NewHyperfocusDetector(st)

	if hd.ShouldWarnHyperfocusEntry(19 * time.Minute) {
		t.Fatal("warned before hyperfocus_min_duration")
	}
	if !hd.ShouldWarnHyperfocusEntry(20 * time.Minute) {
		t.Fatal("did not warn when crossing hyperfocus_min_duration")
	}
	if hd.ShouldWarnHyperfocusEntry(25 * time.Minute) {
		t.Fatal("warned twice in the same focus session")
	}

	hd.resetHyperfocusState()
	if !hd.ShouldWarnHyperfocusEntry(20 * time.Minute) {
		t.Fatal("did not warn again in a new focus session")
	}
}

func TestLevelIncreasePromptIncludesAvailableFunctionCalls(t *testing.T) {
	st := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			Username: "Pilot Alpha One",
			AlertLevels: []models.AlertLevel{
				{Enabled: true, Level: "advisory", Threshold: models.Duration{Duration: 45 * time.Minute}},
				{Enabled: true, Level: "time_critical", Threshold: models.Duration{Duration: 2 * time.Hour}},
			},
		},
	})
	hd := NewHyperfocusDetector(st)

	seq := hd.initialSequence(0, st.AppConfig.AlertLevels[0], 45*time.Minute)
	if len(seq) != 1 || seq[0].Type != models.ActionMagiDecision {
		t.Fatalf("initial sequence = %+v, want appended MAGI_DECIDE", seq)
	}
	scenario := seq[0].Scenario
	for _, want := range []string{"normal operation", "advisory", "trigger_alert", "level_index", "log_decision"} {
		if !strings.Contains(scenario, want) {
			t.Errorf("scenario missing %q: %s", want, scenario)
		}
	}

	// Same level does not append another prompt.
	again := hd.initialSequence(0, st.AppConfig.AlertLevels[0], 50*time.Minute)
	if len(again) != 0 {
		t.Fatalf("same level sequence = %+v, want no extra prompt", again)
	}
}

func TestTriggeredAlertBecomesCurrentLevel(t *testing.T) {
	clearPingActivity(t)
	st := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			AlertLevels: []models.AlertLevel{
				{Enabled: true, Level: "advisory", Threshold: models.Duration{Duration: 45 * time.Minute}},
				{Enabled: true, Level: "time_critical", Threshold: models.Duration{Duration: 2 * time.Hour}},
			},
		},
	})
	act := &Activity{appState: st, hyperfocusDetector: NewHyperfocusDetector(st)}

	if got := act.determineAlertIndex(time.Minute); got != -1 {
		t.Fatalf("before trigger: alert index = %d, want -1", got)
	}
	st.SetCurrentAlertIndex(1)
	st.MarkAlertFirstFired(1, time.Now())
	if got := act.determineAlertIndex(time.Minute); got != 1 {
		t.Fatalf("after trigger: alert index = %d, want 1", got)
	}
	st.ResetAlertState()
	if got := act.determineAlertIndex(time.Minute); got != -1 {
		t.Fatalf("after reset: alert index = %d, want -1", got)
	}
	if got := act.determineAlertIndex(50 * time.Minute); got != 0 {
		t.Fatalf("natural threshold: alert index = %d, want 0", got)
	}
}
