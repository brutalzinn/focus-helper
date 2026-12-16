package actions

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"focus-helper/src/pkg/magi"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
)

func TestMagiDecisionExecutedActionSkipsSpeech(t *testing.T) {
	hookLog := t.TempDir() + "/hook.log"
	t.Setenv("FOCUSHELPER_HOOK_LOG", hookLog)
	origAsk, origSay := askMagi, sayText
	defer func() { askMagi, sayText = origAsk, origSay }()

	var gotScenario string
	askMagi = func(_ context.Context, scenario string) (*magi.Decision, error) {
		gotScenario = scenario
		return &magi.Decision{
			Status: "consensus", Action: "trigger_alert", Executed: true,
			Summary: "alerted",
		}, nil
	}
	spoke := false
	sayText = func(string, speech.Options) error { spoke = true; return nil }

	action := models.ActionConfig{Type: models.ActionMagiDecision}
	if err := executeMagiDecision(context.Background(), action); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(gotScenario, "did not stop") {
		t.Errorf("scenario = %q", gotScenario)
	}
	if spoke {
		t.Error("Magi already triggered an alert; fallback speech should be skipped")
	}
	data, err := os.ReadFile(hookLog)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"decision":"evaluates"`, `"decision":"executes"`, `"reason":"Magi executed trigger_alert`} {
		if !strings.Contains(string(data), want) {
			t.Errorf("hook.log missing %s: %s", want, data)
		}
	}
}

func TestMagiDecisionAnswerIsSpoken(t *testing.T) {
	t.Setenv("FOCUSHELPER_HOOK_LOG", t.TempDir()+"/hook.log")
	origAsk, origSay := askMagi, sayText
	defer func() { askMagi, sayText = origAsk, origSay }()

	askMagi = func(context.Context, string) (*magi.Decision, error) {
		return &magi.Decision{Status: "consensus", Answer: "Stand up and drink water."}, nil
	}
	var spoken string
	sayText = func(text string, _ speech.Options) error { spoken = text; return nil }

	action := models.ActionConfig{Type: models.ActionMagiDecision, Scenario: "custom %subject%"}
	if err := executeMagiDecision(context.Background(), action); err != nil {
		t.Fatal(err)
	}
	if spoken != "Stand up and drink water." {
		t.Errorf("spoken = %q", spoken)
	}
}

func TestBuildMagiScenarioIncludesAllFocusHelperData(t *testing.T) {
	st := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			ProfileName:  "default",
			Username:     "Pilot Alpha One",
			TimeLocation: "America/Sao_Paulo",
			AlertLevels: []models.AlertLevel{{
				Enabled: true, Level: "time_critical",
				Tolerance: 12,
				Threshold: models.Duration{Duration: 2 * time.Hour},
				Repeat: &models.RepeatConfig{
					Interval:      models.Duration{Duration: 5 * time.Minute},
					BackoffFactor: 1.0, MaxInterval: models.Duration{Duration: 5 * time.Minute},
				},
			}},
		},
	})
	st.StartUsage(time.Now().Add(-2 * time.Hour))
	st.LastHumanActivityTime = time.Now().Add(-5 * time.Minute)
	st.RecordSubject("qa-runner", true)
	st.RecordSubject("Programming", false)
	st.Hyperfocus = &models.HyperfocusState{Level: "time_critical", StartTime: time.Now().Add(-3 * time.Minute)}
	st.SetCurrentAlertIndex(0)
	st.MarkAlertFirstFired(0, time.Now().Add(-2*time.Minute))

	got := BuildMagiScenario(st, "The user did not stop after the alert.")
	for _, want := range []string{
		"The user did not stop after the alert.",
		`profile="default"`, `username="Pilot Alpha One"`,
		"continuous_focus=", `subject="Programming"`, "hyperfocus_level=\"time_critical\"",
		"last_triggered=", "repeats=0", "time_critical", "threshold=2h0m0s",
		`human_subject_frequencies={"Programming"=1}`,
		`passive_subject_frequencies={"qa-runner"=1}`,
		"trigger_alert", "trigger_actions", "log_decision", "recent_history:", "database_stats:",
		"DECISION RULES:", "NEVER send a string or bare action name.",
		`"actions":[{"type":"SPEAK_VOICE"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("scenario missing %q:\n%s", want, got)
		}
	}
}
