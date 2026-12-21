package activity

import (
	"fmt"
	"focus-helper/src/pkg/actions"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
	"log"
	"math"
	"strconv"
	"strings"
	"time"
)

type HyperfocusDetector struct {
	appState     *state.AppState
	entryWarned  bool
	highestLevel int
}

func NewHyperfocusDetector(appState *state.AppState) *HyperfocusDetector {
	return &HyperfocusDetector{appState: appState, highestLevel: -1}
}

// ShouldWarnHyperfocusEntry reports whether the continuous usage just crossed
// hyperfocus_min_duration and the entry warning has not played in this session.
func (hd *HyperfocusDetector) ShouldWarnHyperfocusEntry(usageDuration time.Duration) bool {
	if hd.entryWarned || hd.appState == nil || hd.appState.AppConfig == nil {
		return false
	}
	if hd.appState.SensoryPauseActive() {
		return false
	}
	minDuration := hd.appState.AppConfig.HyperfocusMinDuration.Duration
	if minDuration <= 0 || usageDuration < minDuration {
		return false
	}
	hd.entryWarned = true
	return true
}

func (hd *HyperfocusDetector) CheckHyperfocus(alertIndex int, usageDuration time.Duration) {
	log.Printf("Checking hyperfocus... %s", time.Now())
	if alertIndex == -1 {
		return
	}
	if hd.appState != nil && hd.appState.SensoryPauseActive() {
		return
	}

	alertLevel := hd.appState.AppConfig.AlertLevels[alertIndex]
	log.Printf("Checking hyperfocus level... %s", alertLevel.Level)
	now := time.Now()

	lastTriggered, triggeredBefore := hd.appState.TriggeredAt(alertIndex)
	if !triggeredBefore {
		hd.fire(alertIndex, alertLevel, hd.initialSequence(alertIndex, alertLevel, usageDuration), usageDuration, 0)
		hd.appState.MarkAlertFirstFired(alertIndex, now)
		return
	}

	repeatCount := hd.appState.RepeatCount(alertIndex)
	interval, repeats := repeatInterval(alertLevel, repeatCount)
	if !repeats {
		return
	}
	if alertLevel.Repeat != nil && alertLevel.Repeat.MaxRepeats > 0 &&
		repeatCount >= alertLevel.Repeat.MaxRepeats {
		return
	}
	if now.Sub(lastTriggered) < interval {
		return
	}

	hd.fire(alertIndex, alertLevel, repeatActions(alertLevel, repeatCount), usageDuration, repeatCount+1)
	hd.appState.MarkAlertRepeat(alertIndex, now)
}

// initialSequence returns the actions for the first firing of a level. When
// the level increased, it appends MAGI_DECIDE with a prompt describing the
// escalation so Magi can decide what should happen next.
func (hd *HyperfocusDetector) initialSequence(alertIndex int, alertLevel models.AlertLevel, usageDuration time.Duration) []models.ActionConfig {
	sequence := append([]models.ActionConfig(nil), alertLevel.Actions...)
	if alertIndex <= hd.highestLevel {
		return sequence
	}
	previous := hd.highestLevel
	hd.highestLevel = alertIndex
	scenario := hd.levelIncreaseScenario(previous, alertIndex, usageDuration)
	for i := range sequence {
		if sequence[i].Type == models.ActionMagiDecision {
			if strings.TrimSpace(sequence[i].Scenario) == "" {
				sequence[i].Scenario = scenario
			}
			return sequence
		}
	}
	sequence = append(sequence, models.ActionConfig{
		Type:     models.ActionMagiDecision,
		Scenario: scenario,
	})
	return sequence
}

func (hd *HyperfocusDetector) levelLabel(index int) string {
	if index < 0 || hd.appState == nil || hd.appState.AppConfig == nil ||
		index >= len(hd.appState.AppConfig.AlertLevels) {
		return "normal operation"
	}
	return speech.LevelLabel(hd.appState.AppConfig.AlertLevels[index].Level)
}

func (hd *HyperfocusDetector) levelIncreaseScenario(previous, current int, usageDuration time.Duration) string {
	_ = usageDuration // focus time is included with all other state in BuildMagiScenario
	headline := fmt.Sprintf("Focus-helper alert level increased from %s to %s. The user is entering deeper hyperfocus and may not notice.",
		hd.levelLabel(previous), hd.levelLabel(current))
	return actions.BuildMagiScenario(hd.appState, headline)
}

func (hd *HyperfocusDetector) fire(alertIndex int, alertLevel models.AlertLevel, sequence []models.ActionConfig, usageDuration time.Duration, repeat int) {
	label := ""
	if repeat > 0 {
		label = " (repeat " + strconv.Itoa(repeat) + ")"
	}
	log.Printf("[WARNING] HYPERFOCUS DETECTED: Level %s (Index %d, Duration: %v)%s",
		alertLevel.Level, alertIndex, usageDuration.Round(time.Second), label)

	if hd.appState.Hyperfocus == nil || hd.appState.Hyperfocus.Level != alertLevel.Level {
		hd.appState.Hyperfocus = &models.HyperfocusState{
			Level:     alertLevel.Level,
			StartTime: time.Now(),
		}
	}
	RegisterHyperfocusWindow(hd.appState, alertLevel.Level, time.Now())
	if len(sequence) == 0 {
		log.Printf("Alert level %s has no actions for this repeat, nothing to play.", alertLevel.Level)
		return
	}
	go actions.ExecuteSequence(sequence)
}

// repeatInterval returns how long to wait before the next repeat and whether
// repeats are configured at all. A repeat block enables exponential backoff;
// without one the legacy threshold/tolerance interval is kept.
func repeatInterval(level models.AlertLevel, repeatCount int) (time.Duration, bool) {
	base := time.Duration(0)
	backoff := 1.0
	maxInterval := time.Duration(0)

	if level.Repeat != nil {
		base = level.Repeat.Interval.Duration
		if level.Repeat.BackoffFactor > 0 {
			backoff = level.Repeat.BackoffFactor
		}
		maxInterval = level.Repeat.MaxInterval.Duration
	}
	if base <= 0 {
		base = legacyInterval(level)
	}
	if base <= 0 {
		return 0, false
	}

	interval := time.Duration(float64(base) * math.Pow(backoff, float64(repeatCount)))
	if maxInterval > 0 && interval > maxInterval {
		interval = maxInterval
	}
	return interval, true
}

func legacyInterval(level models.AlertLevel) time.Duration {
	if level.Tolerance <= 0 {
		return 0
	}
	return time.Duration(float64(level.Threshold.Duration) / level.Tolerance)
}

// repeatActions rotates the configured sequences so the same words and the
// same loud clip are not replayed on every cycle.
func repeatActions(level models.AlertLevel, repeatIndex int) []models.ActionConfig {
	if level.Repeat == nil || len(level.Repeat.Sequences) == 0 {
		return level.Actions
	}
	sequence := level.Repeat.Sequences[repeatIndex%len(level.Repeat.Sequences)]
	if len(sequence.Actions) == 0 {
		return level.Actions
	}
	return sequence.Actions
}

func (hd *HyperfocusDetector) ProgressiveTimeCheck(usageDuration time.Duration) int {
	highestIndex := -1
	for i, level := range hd.appState.AppConfig.AlertLevels {
		if level.Enabled && usageDuration >= level.Threshold.Duration {
			highestIndex = i
		}
	}
	return highestIndex
}

func (hd *HyperfocusDetector) HandleIdleTransition() {
	if hd.appState.Hyperfocus != nil {
		idleDuration := wallSince(hd.appState.LastHumanActivityTime)
		hfDuration := wallSince(hd.appState.Hyperfocus.StartTime)
		if idleDuration > 0 && hfDuration > 0 {
			proportion := float64(idleDuration) / float64(hfDuration)
			levels := hd.appState.AppConfig.AlertLevels
			currentIndex := -1
			for i, lvl := range levels {
				if lvl.Level == hd.appState.Hyperfocus.Level {
					currentIndex = i
					break
				}
			}
			if currentIndex > -1 {
				stepsDown := int(proportion * float64(len(levels)))
				newIndex := currentIndex - stepsDown
				if newIndex < 0 {
					log.Println("Idle time fully reset hyperfocus level.")
					hd.resetHyperfocusState()
				} else {
					log.Printf("Idle reduced hyperfocus from %s to %s",
						levels[currentIndex].Level, levels[newIndex].Level)
					hd.appState.Hyperfocus.Level = levels[newIndex].Level
					hd.appState.Hyperfocus.StartTime = time.Now()
					hd.clearTriggerState()
				}
			}
		}
	}
}

func (hd *HyperfocusDetector) clearTriggerState() {
	hd.appState.ResetAlertState()
	hd.highestLevel = -1
}

func (hd *HyperfocusDetector) resetHyperfocusState() {
	hd.appState.Hyperfocus = nil
	hd.appState.WarnedIndexes = make(map[int]bool)
	hd.appState.ResetSubjects()
	hd.clearTriggerState()
	hd.entryWarned = false
}
