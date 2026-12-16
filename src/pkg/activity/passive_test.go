package activity

import (
	"testing"
	"time"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/state"
)

func newActivityTestState(t *testing.T, passiveWeight float64) *state.AppState {
	t.Helper()
	st := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			IdleTimeout:           models.Duration{Duration: 10 * time.Minute},
			HyperfocusMinDuration: models.Duration{Duration: time.Hour},
			AlertLevels:           nil,
			PassiveActivity: models.PassiveActivityConfig{
				UsageWeight: &passiveWeight,
			},
		},
	})
	return st
}

func TestPassivePingDoesNotKeepHumanSessionAlive(t *testing.T) {
	st := newActivityTestState(t, 0)
	ConfigurePassive(true, []string{"qa-runner"})
	defer ConfigurePassive(false, nil)

	st.LastHumanActivityTime = time.Now().Add(-11 * time.Minute)
	act := &Activity{
		appState:           st,
		sessionManager:     NewSessionManager(st),
		hyperfocusDetector: NewHyperfocusDetector(st),
		lastMouseX:         1,
		lastMouseY:         1,
	}
	robot = &FakeRobot{X: 1, Y: 1}
	defer func() { robot = RobotWrapper{} }()

	Ping("Claude: qa-runner")
	act.handleActivityCheck(true)

	if !act.isIdle() {
		t.Fatal("a passive ping kept the human idle clock alive")
	}
}

func TestHumanPingRefreshesHumanSession(t *testing.T) {
	st := newActivityTestState(t, 0)
	ConfigurePassive(true, []string{"qa-runner"})
	defer ConfigurePassive(false, nil)

	st.LastHumanActivityTime = time.Now().Add(-11 * time.Minute)
	act := &Activity{
		appState:           st,
		sessionManager:     NewSessionManager(st),
		hyperfocusDetector: NewHyperfocusDetector(st),
		lastMouseX:         1,
		lastMouseY:         1,
	}
	robot = &FakeRobot{X: 1, Y: 1}
	defer func() { robot = RobotWrapper{} }()

	Ping("Claude: my-project")
	act.handleActivityCheck(true)

	if act.isIdle() {
		t.Fatal("a human ping did not refresh the human idle clock")
	}
}

func TestPassiveSubjectUsesSubstringMatch(t *testing.T) {
	ConfigurePassive(true, []string{"qa-runner"})
	defer ConfigurePassive(false, nil)

	if !IsPassiveSubject("Claude: qa-runner") {
		t.Fatal("qa-runner should be passive")
	}
	if IsPassiveSubject("Claude: go") {
		t.Fatal("Claude: go should be human")
	}
}
