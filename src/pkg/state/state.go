package state

import (
	"context"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/variables"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

var currentState *AppState

type AppEvent struct {
	Type    string
	Payload any
}

type AppState struct {
	Hyperfocus               *models.HyperfocusState
	VarProcessor             *variables.Processor
	AppConfig                *models.Config
	IsListening              atomic.Bool
	IsActionRunning          bool
	WarnedIndexes            map[int]bool
	SubjectFrequency         map[string]int
	PassiveSubjectFrequency  map[string]int
	EventChannel             chan AppEvent
	LastActivityTime         time.Time
	LastHumanActivityTime    time.Time
	ContinuousUsageStartTime time.Time
	LastTriggeredLevels      map[int]time.Time
	RepeatCounts             map[int]int
	CurrentSessionID         string

	alertMu           sync.RWMutex
	currentAlertIndex int // -1 = derived from usage thresholds

	usageMu            sync.RWMutex
	passiveSince       time.Time
	passiveElapsed     time.Duration
	passiveUsageWeight float64
	sensoryPausedSince time.Time
	sensoryElapsed     time.Duration

	subjectMu      sync.RWMutex
	currentSubject string
}

type AppStateDependencies struct {
	AppConfig    *models.Config
	VarProcessor *variables.Processor
}

func NewAppState(deps AppStateDependencies) *AppState {
	now := time.Now()
	state := &AppState{
		EventChannel:             make(chan AppEvent, 10),
		WarnedIndexes:            make(map[int]bool),
		SubjectFrequency:         make(map[string]int),
		PassiveSubjectFrequency:  make(map[string]int),
		Hyperfocus:               nil,
		LastActivityTime:         now,
		LastHumanActivityTime:    now,
		ContinuousUsageStartTime: now,
		LastTriggeredLevels:      make(map[int]time.Time),
		RepeatCounts:             make(map[int]int),
		currentAlertIndex:        -1,
		IsActionRunning:          false,
		AppConfig:                deps.AppConfig,
		VarProcessor:             deps.VarProcessor,
	}
	state.IsListening.Store(true)
	if deps.AppConfig != nil {
		state.passiveUsageWeight = deps.AppConfig.PassiveUsageWeight()
	}
	currentState = state
	return state
}

func GetAppState() *AppState {
	return currentState
}

// SetListening updates the flag synchronously and also tells the event loop so
// the change is logged. The synchronous store closes the race where an alert
// starts playing before the event loop has processed the event.
func (appState *AppState) SetListening(listening bool) {
	appState.IsListening.Store(listening)
	eventType := "START_LISTENING"
	if !listening {
		eventType = "STOP_LISTENING"
	}
	select {
	case appState.EventChannel <- AppEvent{Type: eventType}:
	default:
	}
}

func (appState *AppState) Listening() bool {
	return appState.IsListening.Load()
}

// CurrentAlertIndex returns the externally triggered alert level, or -1 when
// the level follows usage thresholds.
func (appState *AppState) CurrentAlertIndex() int {
	appState.alertMu.RLock()
	defer appState.alertMu.RUnlock()
	return appState.currentAlertIndex
}

// SetCurrentAlertIndex makes index the current alert level (used when Magi or
// MCP triggers an alert), so monitoring repeats it like any other alert.
func (appState *AppState) SetCurrentAlertIndex(index int) {
	appState.alertMu.Lock()
	appState.currentAlertIndex = index
	appState.alertMu.Unlock()
}

// TriggeredAt returns when an alert level last fired and whether it has fired.
func (appState *AppState) TriggeredAt(index int) (time.Time, bool) {
	appState.alertMu.RLock()
	defer appState.alertMu.RUnlock()
	at, ok := appState.LastTriggeredLevels[index]
	return at, ok
}

// RepeatCount returns how many repeats have fired for an alert level.
func (appState *AppState) RepeatCount(index int) int {
	appState.alertMu.RLock()
	defer appState.alertMu.RUnlock()
	return appState.RepeatCounts[index]
}

// MarkAlertFirstFired records an alert level's initial firing.
func (appState *AppState) MarkAlertFirstFired(index int, at time.Time) {
	appState.alertMu.Lock()
	defer appState.alertMu.Unlock()
	if appState.LastTriggeredLevels == nil {
		appState.LastTriggeredLevels = make(map[int]time.Time)
	}
	if appState.RepeatCounts == nil {
		appState.RepeatCounts = make(map[int]int)
	}
	appState.LastTriggeredLevels[index] = at
	appState.RepeatCounts[index] = 0
}

// MarkAlertRepeat records one repeat firing for an alert level.
func (appState *AppState) MarkAlertRepeat(index int, at time.Time) {
	appState.alertMu.Lock()
	defer appState.alertMu.Unlock()
	if appState.LastTriggeredLevels == nil {
		appState.LastTriggeredLevels = make(map[int]time.Time)
	}
	if appState.RepeatCounts == nil {
		appState.RepeatCounts = make(map[int]int)
	}
	appState.LastTriggeredLevels[index] = at
	appState.RepeatCounts[index]++
}

// HighestTriggeredLevel returns the highest alert index that has fired or been
// set as current, or -1 when no alert has fired.
func (appState *AppState) HighestTriggeredLevel() int {
	appState.alertMu.RLock()
	defer appState.alertMu.RUnlock()
	highest := appState.currentAlertIndex
	for index := range appState.LastTriggeredLevels {
		if index > highest {
			highest = index
		}
	}
	return highest
}

// ResetAlertState clears trigger timestamps, repeat counts and any triggered
// current alert level.
func (appState *AppState) ResetAlertState() {
	appState.alertMu.Lock()
	defer appState.alertMu.Unlock()
	appState.LastTriggeredLevels = make(map[int]time.Time)
	appState.RepeatCounts = make(map[int]int)
	appState.currentAlertIndex = -1
}

// StartUsage starts a fresh continuous-usage clock. Passive time already
// recorded is discarded.
func (appState *AppState) StartUsage(at time.Time) {
	appState.usageMu.Lock()
	appState.ContinuousUsageStartTime = at
	appState.passiveSince = time.Time{}
	appState.passiveElapsed = 0
	appState.sensoryElapsed = 0
	if !appState.sensoryPausedSince.IsZero() {
		appState.sensoryPausedSince = at
	}
	appState.usageMu.Unlock()
}

// StartSensoryPause excludes time spent on an active body & sensory check
// timer from the continuous usage clock. Calling it again while already paused
// keeps the original pause start so switching sensory items stays continuous.
func (appState *AppState) StartSensoryPause(at time.Time) {
	if at.IsZero() {
		at = time.Now()
	}
	appState.usageMu.Lock()
	defer appState.usageMu.Unlock()
	if !appState.sensoryPausedSince.IsZero() {
		return
	}
	appState.sensoryPausedSince = at
}

// StopSensoryPause ends an active body & sensory check pause and records the
// paused duration so it remains excluded from future usage calculations.
func (appState *AppState) StopSensoryPause(at time.Time) {
	if at.IsZero() {
		at = time.Now()
	}
	appState.usageMu.Lock()
	defer appState.usageMu.Unlock()
	if appState.sensoryPausedSince.IsZero() {
		return
	}
	if at.After(appState.sensoryPausedSince) {
		appState.sensoryElapsed += at.Sub(appState.sensoryPausedSince)
	}
	appState.sensoryPausedSince = time.Time{}
}

// SensoryPauseActive reports whether a sensory check pause is currently open.
func (appState *AppState) SensoryPauseActive() bool {
	appState.usageMu.RLock()
	defer appState.usageMu.RUnlock()
	return !appState.sensoryPausedSince.IsZero()
}

// ResumeUsage restores a usage clock after a restart and treats now as a
// human activity point.
func (appState *AppState) ResumeUsage(start, now time.Time) {
	appState.StartUsage(start)
	appState.LastActivityTime = now
	appState.LastHumanActivityTime = now
}

func (appState *AppState) UsageStart() time.Time {
	appState.usageMu.RLock()
	defer appState.usageMu.RUnlock()
	return appState.ContinuousUsageStartTime
}

// RecordUsageActivity opens or closes a passive stretch. Human activity closes
// it; passive activity opens it.
func (appState *AppState) RecordUsageActivity(at time.Time, passive bool) {
	appState.usageMu.Lock()
	defer appState.usageMu.Unlock()
	if passive {
		if appState.passiveSince.IsZero() {
			appState.passiveSince = at
		}
		return
	}
	appState.closePassiveLocked(at)
}

func (appState *AppState) closePassiveLocked(at time.Time) {
	if appState.passiveSince.IsZero() {
		return
	}
	if at.After(appState.passiveSince) {
		appState.passiveElapsed += at.Sub(appState.passiveSince)
	}
	appState.passiveSince = time.Time{}
}

// UsageDurationAt is the time counted toward alert thresholds with passive
// stretches weighted by passive_activity.usage_weight.
func (appState *AppState) UsageDurationAt(now time.Time) time.Duration {
	appState.usageMu.RLock()
	defer appState.usageMu.RUnlock()

	total := now.Sub(appState.ContinuousUsageStartTime)
	if total < 0 {
		return 0
	}
	passive := appState.passiveElapsed
	if !appState.passiveSince.IsZero() && now.After(appState.passiveSince) {
		passive += now.Sub(appState.passiveSince)
	}
	if passive > total {
		passive = total
	}
	usage := total - passive + time.Duration(float64(passive)*appState.passiveUsageWeight)
	sensory := appState.sensoryElapsed
	if !appState.sensoryPausedSince.IsZero() && now.After(appState.sensoryPausedSince) {
		sensory += now.Sub(appState.sensoryPausedSince)
	}
	if sensory > 0 {
		usage -= sensory
		if usage < 0 {
			usage = 0
		}
	}
	return usage
}

func (appState *AppState) SetSubject(subject string) {
	appState.subjectMu.Lock()
	appState.currentSubject = subject
	appState.subjectMu.Unlock()
}

func (appState *AppState) Subject() string {
	appState.subjectMu.RLock()
	defer appState.subjectMu.RUnlock()
	return appState.currentSubject
}

// RecordSubject counts a subject as human or passive and remembers it for
// alert payloads.
func (appState *AppState) RecordSubject(subject string, passive bool) {
	appState.subjectMu.Lock()
	defer appState.subjectMu.Unlock()
	appState.currentSubject = subject
	if passive {
		appState.PassiveSubjectFrequency[subject]++
		return
	}
	appState.SubjectFrequency[subject]++
}

// SubjectSnapshot copies the counters so callers can inspect them safely.
func (appState *AppState) SubjectSnapshot() (active, passive map[string]int, current string) {
	appState.subjectMu.RLock()
	defer appState.subjectMu.RUnlock()
	active = make(map[string]int, len(appState.SubjectFrequency))
	for k, v := range appState.SubjectFrequency {
		active[k] = v
	}
	passive = make(map[string]int, len(appState.PassiveSubjectFrequency))
	for k, v := range appState.PassiveSubjectFrequency {
		passive[k] = v
	}
	return active, passive, appState.currentSubject
}

func (appState *AppState) ResetSubjects() {
	appState.subjectMu.Lock()
	appState.SubjectFrequency = make(map[string]int)
	appState.PassiveSubjectFrequency = make(map[string]int)
	appState.subjectMu.Unlock()
}

func (appState *AppState) EventLoop(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	log.Println("Event loop started.")
	for {
		select {
		case event, ok := <-appState.EventChannel:
			if !ok {
				log.Println("Event channel closed. Exiting event loop.")
				return
			}
			log.Printf("Event Received: Type=%s", event.Type)
			switch event.Type {
			case "STOP_LISTENING":
				appState.IsListening.Store(false)
				log.Println(">> State changed: Now NOT listening for activity.")
			case "START_LISTENING":
				appState.IsListening.Store(true)
				log.Println(">> State changed: Resumed listening for activity.")
			}
		case <-ctx.Done():
			log.Println("Shutdown signal received. Exiting event loop.")
			return
		}
	}
}
