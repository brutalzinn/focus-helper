package loggin

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// HookEvent is one structured line in ~/Library/Logs/focushelper/hook.log.
type HookEvent struct {
	Timestamp string `json:"timestamp"`
	Tier      string `json:"tier"`
	Decision  string `json:"decision"`
	Reason    string `json:"reason"`
	Source    string `json:"source,omitempty"`
	Event     string `json:"event,omitempty"`
	Subject   string `json:"subject,omitempty"`
}

// HookLogPath returns FOCUSHELPER_HOOK_LOG or the standard macOS log path.
func HookLogPath() string {
	if path := os.Getenv("FOCUSHELPER_HOOK_LOG"); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "hook.log"
	}
	return filepath.Join(home, "Library", "Logs", "focushelper", "hook.log")
}

// WriteHookEvent appends one JSON line to hook.log.
func WriteHookEvent(ev HookEvent) {
	if ev.Timestamp == "" {
		ev.Timestamp = time.Now().Format(time.RFC3339)
	}
	path := HookLogPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.Write(append(line, '\n'))
}
