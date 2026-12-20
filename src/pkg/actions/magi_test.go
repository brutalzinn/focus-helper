package actions

import (
	"context"
	"errors"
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

func TestMagiDecisionToolNameWithoutToolCallsRunsSafeFallback(t *testing.T) {
	cases := []struct {
		name     string
		decision *magi.Decision
	}{
		{"answer tool name", &magi.Decision{Status: "consensus", Answer: "trigger_actions"}},
		{"action tool without execution", &magi.Decision{Status: "consensus", Action: "trigger_alert", Executed: false}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hookLog := t.TempDir() + "/hook.log"
			t.Setenv("FOCUSHELPER_HOOK_LOG", hookLog)
			origAsk, origSay := askMagi, sayText
			prevState := currentAppState
			defer func() {
				askMagi, sayText = origAsk, origSay
				currentAppState = prevState
			}()

			st := state.NewAppState(state.AppStateDependencies{
				AppConfig: &models.Config{
					ProfileName:  "default",
					Username:     "Pilot Alpha One",
					TimeLocation: "UTC",
					AlertLevels:  nil,
				},
			})
			st.StartUsage(time.Now().Add(-90 * time.Minute))
			st.RecordSubject("Programming", false)
			Init(st)

			var gotScenario string
			askMagi = func(_ context.Context, scenario string) (*magi.Decision, error) {
				gotScenario = scenario
				return tc.decision, nil
			}
			var spoken string
			sayText = func(text string, _ speech.Options) error { spoken = text; return nil }

			action := models.ActionConfig{Type: models.ActionMagiDecision, Scenario: "Custom alert"}
			if err := executeMagiDecision(context.Background(), action); err != nil {
				t.Fatal(err)
			}
			if strings.TrimSpace(spoken) == "" || spoken == "trigger_actions" || spoken == "trigger_alert" {
				t.Fatalf("safe fallback spoken = %q, want meaningful SPEAK_VOICE text", spoken)
			}
			if !strings.Contains(spoken, "Programming") {
				t.Errorf("fallback speech missing accumulated subject state: %q", spoken)
			}
			for _, want := range []string{
				"Custom alert",
				"FOCUS-HELPER DATA:",
				"continuous_focus=",
				`subject="Programming"`,
				`human_subject_frequencies={"Programming"=1}`,
			} {
				if !strings.Contains(gotScenario, want) {
					t.Errorf("Magi payload missing %q:\n%s", want, gotScenario)
				}
			}
			data, err := os.ReadFile(hookLog)
			if err != nil {
				t.Fatal(err)
			}
			logText := string(data)
			if strings.Contains(logText, `"decision":"suppresses"`) {
				t.Errorf("fallback logged as suppresses: %s", logText)
			}
			for _, want := range []string{`"decision":"executes"`, "fallback SPEAK_VOICE", "without structured tool_calls"} {
				if !strings.Contains(logText, want) {
					t.Errorf("hook.log missing %q: %s", want, logText)
				}
			}
		})
	}
}

func TestMagiDecisionSpeaksFallbackWhenRequestFails(t *testing.T) {
	t.Setenv("FOCUSHELPER_HOOK_LOG", t.TempDir()+"/hook.log")
	origAsk, origSay := askMagi, sayText
	defer func() { askMagi, sayText = origAsk, origSay }()

	askMagi = func(context.Context, string) (*magi.Decision, error) {
		return nil, errors.New("connection refused")
	}
	var spoken string
	sayText = func(text string, _ speech.Options) error { spoken = text; return nil }

	action := models.ActionConfig{Type: models.ActionMagiDecision}
	err := executeMagiDecision(context.Background(), action)
	if err == nil {
		t.Fatal("expected the magi request error to propagate")
	}
	if strings.TrimSpace(spoken) == "" {
		t.Fatal("a failed Magi request left the user with no spoken feedback")
	}
}

func TestMagiDecisionSpeaksFallbackWhenNoActionAnswerOrSummary(t *testing.T) {
	t.Setenv("FOCUSHELPER_HOOK_LOG", t.TempDir()+"/hook.log")
	origAsk, origSay := askMagi, sayText
	defer func() { askMagi, sayText = origAsk, origSay }()

	askMagi = func(context.Context, string) (*magi.Decision, error) {
		return &magi.Decision{Status: "consensus"}, nil
	}
	var spoken string
	sayText = func(text string, _ speech.Options) error { spoken = text; return nil }

	action := models.ActionConfig{Type: models.ActionMagiDecision}
	if err := executeMagiDecision(context.Background(), action); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(spoken) == "" {
		t.Fatal("Magi returned nothing usable and the user was left with no spoken feedback")
	}
}

func TestMagiDecisionSkipsCleanlyWhenPluginExplicitlyDisabled(t *testing.T) {
	t.Setenv("FOCUSHELPER_HOOK_LOG", t.TempDir()+"/hook.log")
	origAsk := askMagi
	prevState := currentAppState
	defer func() {
		askMagi = origAsk
		currentAppState = prevState
	}()
	disabled := false
	st := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			Plugins: []models.PluginConfig{{Name: "magi", Command: "magi", Enabled: &disabled}},
		},
	})
	Init(st)
	called := false
	askMagi = func(context.Context, string) (*magi.Decision, error) {
		called = true
		return &magi.Decision{Status: "consensus", Answer: "ok"}, nil
	}
	if err := executeMagiDecision(context.Background(), models.ActionConfig{Type: models.ActionMagiDecision}); err != nil {
		t.Fatal(err)
	}
	if called {
		t.Fatal("disabled magi plugin was still contacted")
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
	if strings.Contains(got, "database_stats") || strings.Contains(got, "recent_history") {
		t.Errorf("scenario still contains local database telemetry:\n%s", got)
	}
	for _, want := range []string{
		"The user did not stop after the alert.",
		`profile="default"`, `username="Pilot Alpha One"`,
		"continuous_focus=", `subject="Programming"`, "hyperfocus_level=\"time_critical\"",
		"last_triggered=", "repeats=0", "time_critical", "threshold=2h0m0s",
		`human_subject_frequencies={"Programming"=1}`,
		`passive_subject_frequencies={"qa-runner"=1}`,
		"telemetry_source: OpenTogg", "DECISION RULES:", "NEVER send a string or bare action name.",
		`"actions":[{"type":"SPEAK_VOICE"`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("scenario missing %q:\n%s", want, got)
		}
	}
}
