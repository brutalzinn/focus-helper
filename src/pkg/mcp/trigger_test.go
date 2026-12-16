package mcp

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	"focus-helper/src/pkg/database"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/state"
)

func TestTriggerAlertUpdatesFocusHelperState(t *testing.T) {
	t.Setenv("FOCUSHELPER_OPENTOGG_ENV", filepath.Join(t.TempDir(), "missing.env"))
	db, err := database.Init(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	cfg := &models.Config{
		AlertLevels: []models.AlertLevel{{
			Enabled:   true,
			Level:     "time_critical",
			Threshold: models.Duration{Duration: 2 * time.Hour},
		}},
	}
	app := state.NewAppState(state.AppStateDependencies{AppConfig: cfg, DB: db})
	app.SetCurrentAlertIndex(0)
	s := NewMCPServer(app, db)
	before := time.Now()
	resp := s.handleMethod(MCPRequest{
		JSONRPC: "2.0", ID: 1, Method: "trigger_alert",
		Params: map[string]any{"level_index": float64(0)},
	})
	if resp.Error != nil {
		t.Fatal(resp.Error.Message)
	}

	if app.Hyperfocus == nil || app.Hyperfocus.Level != "time_critical" || app.Hyperfocus.StartTime.Before(before) {
		t.Fatalf("hyperfocus state = %+v", app.Hyperfocus)
	}
	if app.CurrentAlertIndex() != 0 {
		t.Errorf("current alert index = %d, want 0", app.CurrentAlertIndex())
	}
	if at, ok := app.TriggeredAt(0); !ok || at.Before(before) {
		t.Errorf("triggered at = %v ok=%v", at, ok)
	}
	if got := app.RepeatCount(0); got != 0 {
		t.Errorf("repeat count = %d, want 0", got)
	}
}

func TestTriggeredAlertSequenceFillsProfileMagiAction(t *testing.T) {
	t.Setenv("FOCUSHELPER_OPENTOGG_ENV", filepath.Join(t.TempDir(), "missing.env"))
	cfg := &models.Config{
		Username: "Pilot Alpha One",
		AlertLevels: []models.AlertLevel{{
			Enabled: true, Level: "time_critical",
			Actions: []models.ActionConfig{
				{Type: models.ActionSpeak, Text: "alert"},
				{Type: models.ActionMagiDecision},
			},
		}},
	}
	app := state.NewAppState(state.AppStateDependencies{AppConfig: cfg})
	s := NewMCPServer(app, nil)
	seq := s.triggeredAlertSequence(0, cfg.AlertLevels[0], -1, true)
	if len(seq) != 2 {
		t.Fatalf("sequence length = %d, want profile actions without duplicate Magi action", len(seq))
	}
	if seq[1].Type != models.ActionMagiDecision || !strings.Contains(seq[1].Scenario, "Pilot Alpha One") {
		t.Errorf("Magi action = %+v, want filled full-state scenario", seq[1])
	}
}
