package activity

import (
	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/state"
	"sync"
	"time"
)

type hyperfocusWindowState struct {
	mu      sync.Mutex
	active  bool
	key     string
	start   time.Time
	subject string
	level   string
}

var currentHyperfocusWindow hyperfocusWindowState

var (
	enqueueHyperfocusWindow = opentogg.RegisterHyperfocusWindowAsync
	hyperfocusWindowEnabled = func() bool { return opentogg.DefaultClient().Enabled() }
)

func hyperfocusWindowTags(subject string) []string {
	tags := []string{opentogg.TagHiperfoco}
	if isWorkingSubject(subject) {
		tags = append(tags, opentogg.TagWorking)
	}
	return tags
}

// RegisterHyperfocusWindow starts a hyperfocus window on the first trigger and
// extends its end time on every following alert/moment in that window.
func RegisterHyperfocusWindow(appState *state.AppState, level string, at time.Time) {
	if appState == nil || !hyperfocusWindowEnabled() {
		return
	}
	if at.IsZero() {
		at = time.Now()
	}
	if level == "" {
		level = "hyperfocus"
	}
	subject := appState.Subject()
	if subject == "" {
		subject = "General Use"
	}
	currentHyperfocusWindow.mu.Lock()
	if !currentHyperfocusWindow.active || currentHyperfocusWindow.key == "" {
		currentHyperfocusWindow.active = true
		currentHyperfocusWindow.start = at
		currentHyperfocusWindow.key = opentogg.ActivityID(at, "hyperfocus-window")
	}
	currentHyperfocusWindow.subject = subject
	currentHyperfocusWindow.level = level
	key := currentHyperfocusWindow.key
	start := currentHyperfocusWindow.start
	currentHyperfocusWindow.mu.Unlock()
	enqueueHyperfocusWindow(key, start, at, subject, level, hyperfocusWindowTags(subject))
}

// CloseHyperfocusWindow finalizes the active window and sends its final end
// time to OpenTogg.
func CloseHyperfocusWindow(appState *state.AppState, end time.Time) {
	currentHyperfocusWindow.mu.Lock()
	if !currentHyperfocusWindow.active {
		currentHyperfocusWindow.mu.Unlock()
		return
	}
	if end.IsZero() || end.Before(currentHyperfocusWindow.start) {
		end = currentHyperfocusWindow.start
	}
	key := currentHyperfocusWindow.key
	start := currentHyperfocusWindow.start
	subject := currentHyperfocusWindow.subject
	level := currentHyperfocusWindow.level
	currentHyperfocusWindow.active = false
	currentHyperfocusWindow.key = ""
	currentHyperfocusWindow.mu.Unlock()
	enqueueHyperfocusWindow(key, start, end, subject, level, hyperfocusWindowTags(subject))
}
