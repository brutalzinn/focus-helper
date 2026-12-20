package activity

import (
	"strings"
	"time"
)

const (
	contextSwitchWindow   = 15 * time.Minute
	contextSwitchDistinct = 3
)

func hourAt(now time.Time, timeZone string) int {
	if timeZone != "" {
		if loc, err := time.LoadLocation(timeZone); err == nil {
			return now.In(loc).Hour()
		}
	}
	return now.Hour()
}

func isDaytimeHour(hour int) bool {
	return hour >= 6 && hour < 18
}

// curfewLevelName returns the time-of-day override level for active
// development focus: warning 18:00-23:59, time_critical 00:00-05:59.
func curfewLevelName(hour int) string {
	switch {
	case hour >= 18:
		return "warning"
	case hour < 6:
		return "time_critical"
	default:
		return ""
	}
}

// isDevelopmentSubject recognizes coding/agent focus subjects: Claude and
// OpenCode sessions, IDE categories from hyperfocus_associations, and terminal
// or editor app names.
func isDevelopmentSubject(subject string) bool {
	s := strings.ToLower(strings.TrimSpace(subject))
	if s == "" {
		return false
	}
	if strings.HasPrefix(s, "claude:") || strings.HasPrefix(s, "opencode:") {
		return true
	}
	switch s {
	case "programming", "system/devops":
		return true
	}
	for _, keyword := range []string{
		"terminal", "iterm", "termius", "warp", "kitty", "alacritty", "ghostty", "hyper",
		"visual studio code", "vscode", "intellij", "goland", "phpstorm", "webstorm",
		"pycharm", "clion", "rider", "android studio", "xcode", "zed",
		"neovim", "nvim", "vim", "emacs",
	} {
		if strings.Contains(s, keyword) {
			return true
		}
	}
	return false
}

func (m *Activity) alertIndexForLevel(level string) int {
	if m.appState == nil || m.appState.AppConfig == nil {
		return -1
	}
	for i, lvl := range m.appState.AppConfig.AlertLevels {
		if lvl.Enabled && lvl.Level == level {
			return i
		}
	}
	return -1
}

func (m *Activity) developmentFocusActive() bool {
	if m.appState == nil {
		return false
	}
	if isDevelopmentSubject(m.appState.Subject()) {
		return true
	}
	if m.appState.AppConfig != nil {
		if subject := pingSubject(m.appState.AppConfig.IdleTimeout.Duration); isDevelopmentSubject(subject) {
			return true
		}
	}
	return false
}

// recordDevelopmentSubject feeds the shared capacity.Window (not a separate
// ring buffer) so context-switch fatigue and the advisory override in
// determineAlertIndexAt both read from one signal.
func (m *Activity) recordDevelopmentSubject(subject string, at time.Time, passive bool) {
	if m.capacitySvc == nil || !isDevelopmentSubject(subject) {
		return
	}
	tier := "human"
	if passive {
		tier = "passive"
	}
	m.capacitySvc.RecordContextEvent(subject, tier, at)
}

func (m *Activity) resetDevelopmentSubjects() {
	if m.capacitySvc != nil {
		m.capacitySvc.ResetWindow()
	}
}
