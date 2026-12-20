package activity

import (
	"strings"
	"sync"
	"time"
)

type ActivityKind int

const (
	ActivityNone ActivityKind = iota
	ActivityHuman
	ActivityPassive
)

// Pings are activity reported from outside, e.g. by Claude Code hooks, for work
// the mouse/window watcher cannot see (terminals, WSL).
var (
	pingMu          sync.Mutex
	lastPing        time.Time
	lastSubject     string
	lastPingPassive bool
	pendingHuman    bool
	pendingPassive  bool
	passivePatterns []string
	passiveEnabled  = true
)

// ConfigurePassive sets which subjects are background work rather than a human
// at the keyboard. Matching is case-insensitive substring matching.
func ConfigurePassive(enabled bool, patterns []string) {
	pingMu.Lock()
	defer pingMu.Unlock()
	passiveEnabled = enabled
	passivePatterns = append([]string(nil), patterns...)
}

// IsPassiveSubject reports whether subject names background work.
func IsPassiveSubject(subject string) bool {
	pingMu.Lock()
	defer pingMu.Unlock()
	return isPassiveSubjectLocked(subject)
}

func isPassiveSubjectLocked(subject string) bool {
	if !passiveEnabled || subject == "" {
		return false
	}
	lower := strings.ToLower(subject)
	for _, pattern := range passivePatterns {
		pattern = strings.ToLower(strings.TrimSpace(pattern))
		if pattern != "" && strings.Contains(lower, pattern) {
			return true
		}
	}
	return false
}

// Ping records activity now; subject names what is being worked on.
func Ping(subject string) {
	pingMu.Lock()
	passive := isPassiveSubjectLocked(subject)
	pingMu.Unlock()
	PingWithKind(subject, passive)
}

// PingWithKind records an explicit human or passive event. Passive events
// (PostToolUse / tool.execute.after) arrive in bursts and must not rapidly
// switch the active subject: the first passive subject sticks until a human
// event names a new subject.
func PingWithKind(subject string, passive bool) {
	pingMu.Lock()
	defer pingMu.Unlock()
	if passive {
		stale := lastSubject == "" || lastPing.IsZero() || wallSince(lastPing) > 10*time.Minute
		if stale {
			lastSubject = subject
		}
		lastPing = time.Now()
		lastPingPassive = true
		pendingPassive = true
		return
	}
	lastPing = time.Now()
	lastSubject = subject
	lastPingPassive = false
	pendingHuman = true
}

// LastPing is when the last ping arrived.
func LastPing() time.Time {
	pingMu.Lock()
	defer pingMu.Unlock()
	return lastPing
}

// takePingKind consumes the pending pings. One human ping is enough to make
// the interval human.
func takePingKind() ActivityKind {
	pingMu.Lock()
	defer pingMu.Unlock()
	switch {
	case pendingHuman:
		pendingHuman = false
		pendingPassive = false
		return ActivityHuman
	case pendingPassive:
		pendingPassive = false
		return ActivityPassive
	default:
		return ActivityNone
	}
}

// takePing reports whether any ping arrived since the last call.
func takePing() bool {
	return takePingKind() != ActivityNone
}

// pingSubject is the last ping's subject if it is younger than maxAge, else "".
func pingSubject(maxAge time.Duration) string {
	pingMu.Lock()
	defer pingMu.Unlock()
	if lastSubject == "" || wallSince(lastPing) >= maxAge {
		return ""
	}
	return lastSubject
}

// lastPingWasPassive reports the kind of the most recent ping.
func lastPingWasPassive() bool {
	pingMu.Lock()
	defer pingMu.Unlock()
	return lastPingPassive
}

// ResetPings clears pending and last ping state (used when a session resets or
// by tests to isolate package-level hook state).
func ResetPings() {
	pingMu.Lock()
	defer pingMu.Unlock()
	lastPing = time.Time{}
	lastSubject = ""
	lastPingPassive = false
	pendingHuman = false
	pendingPassive = false
}
