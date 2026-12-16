package activity

import (
	"context"
	"fmt"
	"focus-helper/src/pkg/actions"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
	"log"
	"strings"
	"sync"
	"time"
)

type Activity struct {
	lastMouseX         int
	lastMouseY         int
	appState           *state.AppState
	sessionManager     *SessionManager
	hyperfocusDetector *HyperfocusDetector

	subjectVisitsMu sync.Mutex
	subjectVisits   []subjectVisit

	activitySubject string
	activityKind    string
	activitySince   time.Time
}

func NewActivity(appState *state.AppState) *Activity {
	configurePassive(appState.AppConfig)
	x, y := robot.Location()
	return &Activity{
		lastMouseX:         x,
		lastMouseY:         y,
		appState:           appState,
		sessionManager:     NewSessionManager(appState),
		hyperfocusDetector: NewHyperfocusDetector(appState),
	}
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

	for {
		select {
		case <-activityCheckTicker.C:
			m.handleActivityCheck(wasActive)
			wasActive = !m.isIdle()

		case <-subjectCheckTicker.C:
			m.handleSubjectCheck()

		case <-ctx.Done():
			log.Println("Stopping activity monitor due to shutdown signal...")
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
	if kind != ActivityNone {
		passive := kind == ActivityPassive
		m.appState.LastActivityTime = now
		if !passive {
			m.appState.LastHumanActivityTime = now
		}
		m.appState.RecordUsageActivity(now, passive)
		subject := m.appState.Subject()
		if pinged := pingSubject(m.appState.AppConfig.IdleTimeout.Duration); pinged != "" {
			subject = pinged
		}
		m.recordDevelopmentSubject(subject, now)
	}

	isCurrentlyIdle := m.isIdle()

	if !isCurrentlyIdle {
		if !wasActive {
			m.resetState()
			m.sessionManager.CreateSessionIfNeeded()
		}

		usageDuration := m.appState.UsageDurationAt(now)
		if m.hyperfocusDetector.ShouldWarnHyperfocusEntry(usageDuration) {
			log.Printf("User entered hyperfocus after %v", usageDuration.Round(time.Second))
			// Register the hyperfocus moment immediately in OpenTogg with the
			// Hiperfoco tag, then keep the next activity span going.
			RegisterHyperfocusWindow(m.appState, "hyperfocus", now)
			go actions.ExecuteSequence(actions.HyperfocusWarningSequence(speech.Text))
		}
		if subject := m.currentActivitySubject(); subject != "" {
			kindName := "human"
			if kind == ActivityPassive || IsPassiveSubject(subject) {
				kindName = "passive"
			}
			m.trackActivity(now, subject, kindName)
		}
		alertIndex := m.determineAlertIndex(usageDuration)
		m.hyperfocusDetector.CheckHyperfocus(alertIndex, usageDuration)
	} else {
		if wasActive {
			m.flushActivity(now)
			m.handleIdle()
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
	m.recordDevelopmentSubject(subject, time.Now())
	active, passiveFreq, _ := m.appState.SubjectSnapshot()
	log.Printf("Subject detected: %s (passive=%v). Human frequencies: %v Passive frequencies: %v",
		subject, passive, active, passiveFreq)
	if !passive {
		m.sessionManager.UpdateSessionSubject(subject)
	}
}

func (m *Activity) determineAlertIndex(usageDuration time.Duration) int {
	return m.determineAlertIndexAt(time.Now(), usageDuration)
}

func (m *Activity) determineAlertIndexAt(now time.Time, usageDuration time.Duration) int {
	alertIndex := -1
	if m.appState != nil && m.appState.AppConfig != nil {
		hour := hourAt(now, m.appState.AppConfig.TimeLocation)
		if m.developmentFocusActive() {
			if level := curfewLevelName(hour); level != "" {
				if idx := m.alertIndexForLevel(level); idx > alertIndex {
					alertIndex = idx
				}
			}
		}
		if isDaytimeHour(hour) && m.hasContextSwitching(now) {
			if idx := m.alertIndexForLevel("advisory"); idx > alertIndex {
				alertIndex = idx
			}
		}
	}
	if idx := m.hyperfocusDetector.ProgressiveTimeCheck(usageDuration); idx > alertIndex {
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
	return time.Since(m.appState.LastHumanActivityTime) > m.appState.AppConfig.IdleTimeout.Duration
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

func (m *Activity) trackActivity(at time.Time, subject, kind string) {
	if subject == "" {
		return
	}
	if m.activitySince.IsZero() {
		m.activitySubject, m.activityKind, m.activitySince = subject, kind, at
		return
	}
	if subject == m.activitySubject && kind == m.activityKind {
		return
	}
	m.flushActivity(at)
	m.activitySubject, m.activityKind, m.activitySince = subject, kind, at
}

func (m *Activity) flushActivity(at time.Time) {
	if m.activitySince.IsZero() {
		return
	}
	started := m.activitySince
	subject := m.activitySubject
	m.activitySubject, m.activityKind, m.activitySince = "", "", time.Time{}
	elapsed := at.Sub(started)
	if elapsed <= 0 || !opentogg.DefaultClient().Enabled() {
		return
	}
	var tags []string
	if m.isHyperfocusAt(at) {
		tags = append(tags, opentogg.TagHiperfoco)
	}
	if isWorkingSubject(subject) {
		tags = append(tags, opentogg.TagWorking)
	}
	if tags == nil {
		tags = []string{}
	}
	desc := fmt.Sprintf("Tracking: %s · %s", subject, elapsed.Round(time.Second))
	if len(tags) > 0 {
		desc = fmt.Sprintf("Tracking: %s · %s · #%s", subject, elapsed.Round(time.Second), strings.Join(tags, " #"))
	}
	opentogg.RegisterAsync(opentogg.Moment{
		ID:          opentogg.ActivityID(started, subject),
		Description: desc,
		Subject:     subject,
		Level:       "activity",
		StartedAt:   started,
		EndedAt:     at,
		Tags:        tags,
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

	m.hyperfocusDetector.HandleIdleTransition()
	m.sessionManager.EndSession()
	if sessionDuration < m.appState.AppConfig.HyperfocusMinDuration.Duration {
		log.Printf("Session ended, duration (%v) too short to log.", sessionDuration.Round(time.Second))
	}
}
