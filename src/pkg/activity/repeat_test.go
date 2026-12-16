package activity

import (
	"testing"
	"time"

	"focus-helper/src/pkg/models"
)

func TestRepeatIntervalBacksOffAndCaps(t *testing.T) {
	level := models.AlertLevel{
		Threshold: models.Duration{Duration: 2 * time.Hour},
		Repeat: &models.RepeatConfig{
			Interval:      models.Duration{Duration: 10 * time.Minute},
			BackoffFactor: 1.5,
			MaxInterval:   models.Duration{Duration: 2 * time.Hour},
			MaxRepeats:    6,
		},
	}

	cases := map[int]time.Duration{
		0:  10 * time.Minute,
		1:  15 * time.Minute,
		2:  22*time.Minute + 30*time.Second,
		10: 2 * time.Hour,
	}
	for repeat, want := range cases {
		got, ok := repeatInterval(level, repeat)
		if !ok {
			t.Fatalf("repeat %d: no interval", repeat)
		}
		if got != want {
			t.Errorf("repeat %d: interval = %v, want %v", repeat, got, want)
		}
	}
}

func TestTimeCriticalBackoffScheduleCapsAt15m(t *testing.T) {
	level := models.AlertLevel{
		Repeat: &models.RepeatConfig{
			Interval:      models.Duration{Duration: 5 * time.Minute},
			BackoffFactor: 1.5,
			MaxInterval:   models.Duration{Duration: 15 * time.Minute},
		},
	}
	want := []time.Duration{
		5 * time.Minute,
		7*time.Minute + 30*time.Second,
		11*time.Minute + 15*time.Second,
		15 * time.Minute,
		15 * time.Minute,
	}
	for repeat, w := range want {
		got, ok := repeatInterval(level, repeat)
		if !ok || got != w {
			t.Errorf("repeat %d: interval = %v ok=%v, want %v", repeat, got, ok, w)
		}
	}
}

func TestRepeatUsesLegacyToleranceWithoutRepeatBlock(t *testing.T) {
	level := models.AlertLevel{
		Threshold: models.Duration{Duration: 2 * time.Hour},
		Tolerance: 12,
	}
	got, ok := repeatInterval(level, 0)
	if !ok || got != 10*time.Minute {
		t.Fatalf("interval = %v ok=%v, want 10m", got, ok)
	}

	level.Tolerance = 0
	if _, ok := repeatInterval(level, 0); ok {
		t.Fatal("tolerance 0 must not repeat")
	}
}

func TestRepeatActionsRotate(t *testing.T) {
	first := []models.ActionConfig{{Type: models.ActionSpeak, Text: "first"}}
	second := []models.ActionConfig{{Type: models.ActionSpeak, Text: "second"}}
	level := models.AlertLevel{
		Actions: first,
		Repeat: &models.RepeatConfig{
			Sequences: []models.ActionSequenceConfig{
				{Actions: first},
				{Actions: second},
			},
		},
	}

	if got := repeatActions(level, 0)[0].Text; got != "first" {
		t.Errorf("repeat 0 text = %q", got)
	}
	if got := repeatActions(level, 1)[0].Text; got != "second" {
		t.Errorf("repeat 1 text = %q", got)
	}
	if got := repeatActions(level, 2)[0].Text; got != "first" {
		t.Errorf("repeat 2 text = %q", got)
	}
}
