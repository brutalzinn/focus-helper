package activity

import (
	"sync"
	"time"
)

// Pings are activity reported from outside, e.g. by Claude Code hooks, for work
// the mouse/window watcher cannot see (terminals, WSL).
var (
	pingMu      sync.Mutex
	lastPing    time.Time
	lastSubject string
	pending     bool
)

// Ping records activity now; subject names what is being worked on.
func Ping(subject string) {
	pingMu.Lock()
	defer pingMu.Unlock()
	lastPing = time.Now()
	lastSubject = subject
	pending = true
}

// LastPing is when the last ping arrived.
func LastPing() time.Time {
	pingMu.Lock()
	defer pingMu.Unlock()
	return lastPing
}

// takePing reports whether a ping arrived since the last call.
func takePing() bool {
	pingMu.Lock()
	defer pingMu.Unlock()
	p := pending
	pending = false
	return p
}

// pingSubject is the last ping's subject if it is younger than maxAge, else "".
func pingSubject(maxAge time.Duration) string {
	pingMu.Lock()
	defer pingMu.Unlock()
	if lastSubject == "" || time.Since(lastPing) >= maxAge {
		return ""
	}
	return lastSubject
}
