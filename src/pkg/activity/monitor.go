package activity

import (
	"context"
	"focus-helper/src/pkg/actions"
	"focus-helper/src/pkg/capacity"
	"focus-helper/src/pkg/focustime"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
	"log"
	"os"
	"strings"
	"sync"
	"time"
)

var registerActivity = opentogg.RegisterAsync

// Go's monotonic clock stops while macOS sleeps, so idle checks strip it and
// compare wall time, which keeps counting through sleep.
var wallNow = func() time.Time { return time.Now().Round(0) }

func wallSince(t time.Time) time.Duration { return wallNow().Sub(t.Round(0)) }

type Activity struct {
	lastMouseX         int
	lastMouseY         int
	appState           *state.AppState
	hyperfocusDetector *HyperfocusDetector

	activitySubject string
	activityKind    string
	activityTag     string
	activitySince   time.Time
	tracker         *focustime.Tracker

	capacitySvc   *capacity.Service
	cooldownQuiet time.Duration
}

// SetCapacityService wires the shared capacity.Service into the alert-tier
// pipeline (context-switch fatigue) and the cooldown reset check. quiet is
// the true-quiet-window duration (models.Config.CapacityCooldownQuiet()).
func (m *Activity) SetCapacityService(svc *capacity.Service, quiet time.Duration) {
	m.capacitySvc = svc
	m.cooldownQuiet = quiet
}

func NewActivity(appState *state.AppState) *Activity {
	configurePassive(appState.AppConfig)
	x, y := robot.Location()
	act := &Activity{
		lastMouseX:         x,
		lastMouseY:         y,
		appState:           appState,
		hyperfocusDetector: NewHyperfocusDetector(appState),
		// Context-switch tracking always has a service to query; main.go
		// replaces this default with one backed by real persistence/notify
		// via SetCapacityService once the daemon's config is loaded.
		capacitySvc:   capacity.NewService(nil, nil, nil, contextSwitchWindow),
		cooldownQuiet: 10 * time.Minute,
	}
	configured := ""
	if appState != nil && appState.AppConfig != nil {
		configured = appState.AppConfig.FocusTimeFile
		if strings.TrimSpace(configured) == "" {
			configured = appState.AppConfig.TimeTrackingFile
		}
	}
	path := focustime.PathForConfig(configured)
	if tracker, err := focustime.Open(path); err != nil {
		log.Printf("Built-in focus-time tracker unavailable (%s): %v", path, err)
	} else {
		act.tracker = tracker
		log.Printf("Built-in focus-time tracker: %s", path)
	}
	return act
}

// ensureTracker lazily opens the configured plain-text tracker for tests or
// callers that construct Activity directly instead of through NewActivity.
// It only opens an implicit default path when NewActivity initialized it; a
// direct literal needs an explicit config/env path so unit tests stay hermetic.
func (m *Activity) ensureTracker() *focustime.Tracker {
	if m.tracker != nil {
		return m.tracker
	}
	configured := ""
	if m.appState != nil && m.appState.AppConfig != nil {
		configured = m.appState.AppConfig.FocusTimeFile
		if strings.TrimSpace(configured) == "" {
			configured = m.appState.AppConfig.TimeTrackingFile
		}
	}
	if strings.TrimSpace(configured) == "" {
		for _, key := range []string{
			"FOCUSHELPER_FOCUS_TIME_FILE",
			"FOCUSHELPER_TIME_TRACKING_FILE",
			"FOCUSHELPER_TIME_FILE",
		} {
			if v := strings.TrimSpace(os.Getenv(key)); v != "" {
				configured = v
				break
			}
		}
	}
	if strings.TrimSpace(configured) == "" {
		return nil
	}
	path := focustime.PathForConfig(configured)
	tracker, err := focustime.Open(path)
	if err != nil {
		log.Printf("Built-in focus-time tracker unavailable (%s): %v", path, err)
		return nil
	}
	m.tracker = tracker
	return m.tracker
}

func configurePassive(cfg *models.Config) {
	if cfg == nil {
		ConfigurePassive(false, nil)
		return
	}
	ConfigurePassive(cfg.PassiveActivityEnabled(), cfg.PassiveSubjectPatterns())
}

// detectActivity consumes one activity sample. A mouse movement is always
// human; a ping keeps the kind reported by the hook subject.
func (m *Activity) detectActivity() ActivityKind {
	kind := takePingKind()
	currentX, currentY := robot.Location()
	if currentX != m.lastMouseX || currentY != m.lastMouseY {
		m.lastMouseX = currentX
		m.lastMouseY = currentY
		return ActivityHuman
	}
	return kind
}

func (m *Activity) HasActivity() bool {
	return m.detectActivity() != ActivityNone
}

func (m *Activity) ActivityLoop(ctx context.Context, wg *sync.WaitGroup) {
	defer wg.Done()
	log.Println("Activity monitor started.")

	activityCheckTicker := time.NewTicker(m.appState.AppConfig.ActivityCheckRate.Duration)
	defer activityCheckTicker.Stop()

	subjectCheckTicker := time.NewTicker(1 * time.Minute)
	defer subjectCheckTicker.Stop()

	wasActive := !m.isIdle()
	lastTick := time.Now()

	for {
		select {
		case <-activityCheckTicker.C:
			now := time.Now()
			if wasActive {
				if gap := now.Round(0).Sub(lastTick.Round(0)); gap > m.appState.AppConfig.IdleTimeout.Duration {
					log.Printf("Detected a %v gap since the last tick (system sleep?); closing the open session as of %v instead of extending it across the gap.",
						gap.Round(time.Second), lastTick)
					CloseHyperfocusWindow(m.appState, lastTick)
					m.flushActivity(lastTick)
					m.hyperfocusDetector.HandleIdleTransition()
					ResetPings()
					wasActive = false
				}
			}
			lastTick = now
			m.handleActivityCheck(wasActive)
			wasActive = !m.isIdle()

		case <-subjectCheckTicker.C:
			m.handleSubjectCheck()

		case <-ctx.Done():
			log.Println("Stopping activity monitor due to shutdown signal...")
			m.flushActivity(time.Now())
			return
		}
	}
}

func (m *Activity) handleActivityCheck(wasActive bool) {
	if !m.appState.Listening() {
		return
	}

	kind := m.detectActivity()
	now := time.Now()
	eventSubject := ""
	if kind != ActivityNone {
		passive := kind == ActivityPassive
		m.appState.LastActivityTime = now
		if !passive {
			m.appState.LastHumanActivityTime = now
		}
		m.appState.RecordUsageActivity(now, passive)
		eventSubject = m.appState.Subject()
		if pinged := pingSubject(m.appState.AppConfig.IdleTimeout.Duration); pinged != "" {
			eventSubject = pinged
		}
		m.recordDevelopmentSubject(eventSubject, now, passive)
	}

	isCurrentlyIdle := m.isIdle()

	if !isCurrentlyIdle {
		if !wasActive {
			m.resetState()
		}

		usageDuration := m.appState.UsageDurationAt(now)
		if m.hyperfocusDetector.ShouldWarnHyperfocusEntry(usageDuration) {
			log.Printf("User entered hyperfocus after %v", usageDuration.Round(time.Second))
			// Register the hyperfocus moment immediately in OpenTogg with the
			// Hiperfoco tag, then keep the next activity span going.
			RegisterHyperfocusWindow(m.appState, "hyperfocus", now)
			go actions.ExecuteSequence(actions.HyperfocusWarningSequence(speech.Text))
		}
		subject := eventSubject
		if subject == "" {
			subject = m.currentActivitySubject()
		}
		if subject != "" {
			m.trackActivity(now, subject, m.tierForKind(kind, subject))
		}
		alertIndex := m.determineAlertIndex(usageDuration)
		m.hyperfocusDetector.CheckHyperfocus(alertIndex, usageDuration)
	} else {
		// Human focus session is idle. Passive-only work can still be tracked
		// as Relax using its own last_activity cutoff, without waking the human
		// session/hyperfocus state.
		if wasActive {
			m.flushActivity(now)
			m.handleIdle()
		}
		timeout := m.appState.AppConfig.IdleTimeout.Duration
		passiveIdle := wallSince(m.appState.LastActivityTime) > timeout
		if !m.activitySince.IsZero() {
			switch {
			case m.activityKind != "passive":
				m.flushActivity(now)
			case passiveIdle:
				m.flushActivity(now)
				ResetPings()
			case kind == ActivityPassive && eventSubject != "":
				m.trackActivity(now, eventSubject, "passive")
			default:
				m.trackActivity(now, m.activitySubject, "passive")
			}
		} else if kind == ActivityPassive && eventSubject != "" && !passiveIdle {
			m.trackActivity(now, eventSubject, "passive")
		}
	}
}

func (m *Activity) handleSubjectCheck() {
	if !m.appState.Listening() || m.isIdle() {
		return
	}

	subject := pingSubject(m.appState.AppConfig.IdleTimeout.Duration)
	passive := false
	if subject == "" {
		subject = DetectSubject(m.appState.AppConfig.HyperfocusAssociations)
	} else {
		passive = lastPingWasPassive()
	}

	m.appState.RecordSubject(subject, passive)
	m.recordDevelopmentSubject(subject, time.Now(), passive)
	active, passiveFreq, _ := m.appState.SubjectSnapshot()
	log.Printf("Subject detected: %s (passive=%v). Human frequencies: %v Passive frequencies: %v",
		subject, passive, active, passiveFreq)

}

func (m *Activity) determineAlertIndex(usageDuration time.Duration) int {
	return m.determineAlertIndexAt(time.Now(), usageDuration)
}

func (m *Activity) determineAlertIndexAt(now time.Time, usageDuration time.Duration) int {
	alertIndex := -1
	// One context-switch signal (capacity.Window, fed by recordDevelopmentSubject)
	// drives both the immediate "too many contexts" advisory override and the
	// fatigue multiplier on usage duration below, instead of two independent
	// sliding windows that could disagree.
	eval := capacity.Evaluation{FatigueMultiplier: 1}
	if m.capacitySvc != nil {
		eval = m.capacitySvc.EvaluateWindow(now, m.cooldownQuiet)
	}
	if m.appState != nil && m.appState.AppConfig != nil {
		hour := hourAt(now, m.appState.AppConfig.TimeLocation)
		if m.developmentFocusActive() {
			if level := curfewLevelName(hour); level != "" {
				if idx := m.alertIndexForLevel(level); idx > alertIndex {
					alertIndex = idx
				}
			}
		}
		if isDaytimeHour(hour) && eval.DistinctContexts >= contextSwitchDistinct {
			if idx := m.alertIndexForLevel("advisory"); idx > alertIndex {
				alertIndex = idx
			}
		}
	}
	// Fatigue shortens the time to the next tier: scale usage up rather than
	// mutating the configured thresholds.
	effectiveUsage := time.Duration(float64(usageDuration) * eval.FatigueMultiplier)
	if idx := m.hyperfocusDetector.ProgressiveTimeCheck(effectiveUsage); idx > alertIndex {
		alertIndex = idx
	}
	if current := m.appState.CurrentAlertIndex(); current > alertIndex {
		alertIndex = current
	}
	return alertIndex
}

// isIdle measures human input only. Background pings keep LastActivityTime
// fresh for display, but they must not keep a human hyperfocus session alive.
func (m *Activity) isIdle() bool {
	return wallSince(m.appState.LastHumanActivityTime) > m.appState.AppConfig.IdleTimeout.Duration
}

func (m *Activity) currentActivitySubject() string {
	if m.appState == nil {
		return ""
	}
	subject := m.appState.Subject()
	if m.appState.AppConfig != nil {
		if pinged := pingSubject(m.appState.AppConfig.IdleTimeout.Duration); pinged != "" {
			subject = pinged
		}
	}
	return subject
}

func isWorkingSubject(subject string) bool {
	if isDevelopmentSubject(subject) {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(subject)) {
	case "design", "notes":
		return true
	}
	return false
}

// tierForKind turns an activity sample into the tracking tier. With no new
// sample, an active interval keeps its tier; passive-only work starts Relax.
func (m *Activity) tierForKind(kind ActivityKind, subject string) string {
	switch kind {
	case ActivityHuman:
		return "human"
	case ActivityPassive:
		return "passive"
	}
	if !m.activitySince.IsZero() && m.activityKind != "" {
		return m.activityKind
	}
	if IsPassiveSubject(subject) {
		return "passive"
	}
	return "human"
}

func (m *Activity) stateTag(at time.Time, kind string) string {
	if m.isHyperfocusAt(at) {
		return focustime.TagHiperfoco
	}
	if kind == "passive" {
		return focustime.TagRelax
	}
	return focustime.TagWorking
}

func openToggTagName(tag string) string {
	switch strings.ToLower(strings.TrimPrefix(strings.TrimSpace(tag), "#")) {
	case "relax":
		return opentogg.TagRelax
	case "hiperfoco", "hyperfocus":
		return opentogg.TagHiperfoco
	default:
		return opentogg.TagWorking
	}
}

func (m *Activity) trackActivity(at time.Time, subject, kind string) {
	if subject == "" {
		return
	}
	if m.activitySince.IsZero() {
		m.startActivity(at, subject, kind)
		return
	}
	effectiveSubject, effectiveKind := subject, kind
	if kind == "passive" {
		// Passive noise keeps the active subject/tier; it cannot rename a
		// running interval or turn human work back into Relax.
		effectiveSubject = m.activitySubject
		effectiveKind = m.activityKind
	}
	tag := m.stateTag(at, effectiveKind)
	if effectiveSubject == m.activitySubject && tag == m.activityTag {
		// Same visible session: update the active line/entry in place.
		m.activityKind = effectiveKind
		m.updateActivity(at, tag)
		return
	}
	m.flushActivity(at)
	m.startActivity(at, effectiveSubject, effectiveKind)
}

func (m *Activity) startActivity(at time.Time, subject, kind string) {
	tag := m.stateTag(at, kind)
	m.activitySubject, m.activityKind, m.activityTag, m.activitySince = subject, kind, tag, at
	m.trackFile(at, subject, tag)
}

func (m *Activity) updateActivity(at time.Time, tag string) {
	m.activityTag = tag
	m.trackFile(at, m.activitySubject, tag)
	m.registerActivity(m.activitySubject, m.activitySince, at, m.activityKind, tag)
}

func (m *Activity) trackFile(at time.Time, subject, tag string) {
	tracker := m.ensureTracker()
	if tracker == nil {
		return
	}
	if err := tracker.Track(at, subject, tag); err != nil {
		log.Printf("Focus-time file update failed: %v", err)
	}
}

// idleCutoff caps an interval's end to the relevant activity timestamp plus
// the configured idle timeout, so sleep/hibernation never inflates tracked
// time. Human intervals use last_human_activity; passive ones use last_activity.
func (m *Activity) idleCutoff(at time.Time, kind string) time.Time {
	if m.appState == nil || m.appState.AppConfig == nil {
		return at
	}
	timeout := m.appState.AppConfig.IdleTimeout.Duration
	if timeout <= 0 {
		return at
	}
	var last time.Time
	if kind == "passive" {
		last = m.appState.LastActivityTime
	} else {
		last = m.appState.LastHumanActivityTime
	}
	if last.IsZero() {
		return at
	}
	cutoff := last.Add(timeout)
	if at.After(cutoff) {
		return cutoff
	}
	return at
}

func (m *Activity) flushActivity(at time.Time) {
	if m.activitySince.IsZero() {
		return
	}
	started := m.activitySince
	subject := m.activitySubject
	kind := m.activityKind
	tag := m.activityTag
	end := m.idleCutoff(at, kind)
	if end.Before(started) {
		end = started
	}
	m.activitySubject, m.activityKind, m.activityTag, m.activitySince = "", "", "", time.Time{}
	if tracker := m.ensureTracker(); tracker != nil {
		if err := tracker.Close(end); err != nil {
			log.Printf("Focus-time file finalize failed: %v", err)
		}
	}
	m.registerActivity(subject, started, end, kind, tag)
	if opentogg.DefaultClient().Enabled() {
		opentogg.ForgetActivityAsync(opentogg.ActivityID(started, subject))
	}
}

func (m *Activity) registerActivity(subject string, started, at time.Time, kind, tag string) {
	if at.Before(started) {
		at = started
	}
	elapsed := at.Sub(started)
	if elapsed <= 0 || !opentogg.DefaultClient().Enabled() {
		return
	}
	if tag == "" {
		tag = m.stateTag(at, kind)
	}
	registerActivity(opentogg.Moment{
		ID:          opentogg.ActivityID(started, subject),
		Description: opentogg.FormatTrackingDescription(subject),
		Subject:     subject,
		Level:       "activity",
		StartedAt:   started,
		EndedAt:     at,
		Tags:        []string{openToggTagName(tag)},
	})
}

func (m *Activity) isHyperfocusAt(at time.Time) bool {
	if m.appState == nil {
		return false
	}
	if m.appState.Hyperfocus != nil {
		return true
	}
	if m.appState.AppConfig != nil && m.appState.AppConfig.HyperfocusMinDuration.Duration > 0 {
		return m.appState.UsageDurationAt(at) >= m.appState.AppConfig.HyperfocusMinDuration.Duration
	}
	return false
}

func (m *Activity) resetState() {
	log.Println("User is back. Reset app state.")
	now := time.Now()
	CloseHyperfocusWindow(m.appState, now)
	m.flushActivity(now)
	m.appState.StartUsage(now)
	m.appState.LastActivityTime = now
	m.appState.LastHumanActivityTime = now
	m.resetDevelopmentSubjects()
	m.hyperfocusDetector.resetHyperfocusState()

	action := models.ActionConfig{
		Type: models.ActionSpeak,
		Text: speech.Text("user_idle_back"),
	}
	go actions.ExecuteSequence([]models.ActionConfig{action})
}

func (m *Activity) handleIdle() {
	log.Println("User became idle. Finalizing session.")
	now := time.Now()
	sessionDuration := m.appState.UsageDurationAt(now)
	end := now
	if !m.appState.LastHumanActivityTime.IsZero() {
		end = m.appState.LastHumanActivityTime
	}
	CloseHyperfocusWindow(m.appState, end)
	m.flushActivity(now)
	ResetPings()

	m.hyperfocusDetector.HandleIdleTransition()
	if sessionDuration < m.appState.AppConfig.HyperfocusMinDuration.Duration {
		log.Printf("Session ended, duration (%v) too short to log.", sessionDuration.Round(time.Second))
	}
}
