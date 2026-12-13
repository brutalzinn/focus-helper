package activity

import (
	"context"
	"focus-helper/src/pkg/actions"
	"focus-helper/src/pkg/database"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
	"log"
	"sync"
	"time"
)

type Activity struct {
	lastMouseX         int
	lastMouseY         int
	appState           *state.AppState
	sessionManager     *SessionManager
	hyperfocusDetector *HyperfocusDetector
}

func NewActivity(appState *state.AppState) *Activity {
	x, y := robot.Location()
	return &Activity{
		lastMouseX:         x,
		lastMouseY:         y,
		appState:           appState,
		sessionManager:     NewSessionManager(appState),
		hyperfocusDetector: NewHyperfocusDetector(appState),
	}
}

func (m *Activity) HasActivity() bool {
	if takePing() {
		return true
	}
	currentX, currentY := robot.Location()
	if currentX != m.lastMouseX || currentY != m.lastMouseY {
		m.lastMouseX = currentX
		m.lastMouseY = currentY
		return true
	}
	return false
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
	if m.HasActivity() {
		m.appState.LastActivityTime = time.Now()
	}

	isCurrentlyIdle := m.isIdle()

	if !isCurrentlyIdle {
		if !wasActive {
			m.resetState()
			m.sessionManager.CreateSessionIfNeeded()
		}

		usageDuration := time.Since(m.appState.ContinuousUsageStartTime)
		alertIndex := m.determineAlertIndex(usageDuration)
		m.hyperfocusDetector.CheckHyperfocus(alertIndex, usageDuration)
	} else {
		if wasActive {
			m.handleIdle()
		}
	}
}

func (m *Activity) handleSubjectCheck() {
	if !m.isIdle() {
		subject := pingSubject(m.appState.AppConfig.IdleTimeout.Duration)
		if subject == "" {
			subject = DetectSubject(m.appState.AppConfig.HyperfocusAssociations)
		}
		m.appState.SubjectFrequency[subject]++
		log.Printf("Subject detected: %s. Frequencies: %v", subject, m.appState.SubjectFrequency)
		m.sessionManager.UpdateSessionSubject(subject)
	}
}

func (m *Activity) determineAlertIndex(usageDuration time.Duration) int {
	return m.hyperfocusDetector.ProgressiveTimeCheck(usageDuration)
}

func (m *Activity) isIdle() bool {
	return time.Since(m.appState.LastActivityTime) > m.appState.AppConfig.IdleTimeout.Duration
}

func (m *Activity) resetState() {
	log.Println("User is back. Reset app state.")
	now := time.Now()
	m.appState.ContinuousUsageStartTime = now
	m.appState.LastActivityTime = now
	m.hyperfocusDetector.resetHyperfocusState()

	action := models.ActionConfig{
		Type: models.ActionSpeak,
		Text: speech.Text("user_idle_back"),
	}
	go actions.ExecuteSequence([]models.ActionConfig{action})
}

func (m *Activity) handleIdle() {
	log.Println("User became idle. Finalizing session.")
	sessionDuration := time.Since(m.appState.ContinuousUsageStartTime)

	m.hyperfocusDetector.HandleIdleTransition()
	m.sessionManager.EndSession()

	if sessionDuration >= m.appState.AppConfig.HyperfocusMinDuration.Duration {
		mainSubject := GetMainSubject(m.appState.SubjectFrequency, m.appState.AppConfig.HyperfocusAssociations)
		database.LogHyperfocusSession(
			m.appState.DB,
			m.appState.ContinuousUsageStartTime,
			m.appState.LastActivityTime,
			mainSubject,
		)
	} else {
		log.Printf("Session ended, duration (%v) too short to log.", sessionDuration.Round(time.Second))
	}
}
