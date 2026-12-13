package activity

import (
	"testing"
	"time"
)

// A ping (e.g. from a Claude Code hook) counts as activity once, even if the mouse never moved.
func TestPingCountsAsActivity(t *testing.T) {
	original := robot
	defer func() { robot = original }()
	robot = &FakeRobot{X: 1, Y: 1}
	act := &Activity{lastMouseX: 1, lastMouseY: 1}

	if act.HasActivity() {
		t.Fatal("activity without ping or mouse move")
	}
	Ping("Claude: goboeing")
	if !act.HasActivity() {
		t.Fatal("ping not counted as activity")
	}
	if act.HasActivity() {
		t.Fatal("one ping counted twice")
	}
}

// The subject a ping names wins over the window title while pings are recent.
func TestPingSubject(t *testing.T) {
	Ping("Claude: goboeing")
	if got := pingSubject(time.Minute); got != "Claude: goboeing" {
		t.Errorf("pingSubject = %q", got)
	}
	if got := pingSubject(0); got != "" {
		t.Errorf("stale ping subject still used: %q", got)
	}
}
