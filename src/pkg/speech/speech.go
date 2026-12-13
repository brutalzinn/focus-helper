// Package speech holds the tower's English texts and speaks through goboeing.
package speech

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"focus-helper/src/pkg/audio"
	"focus-helper/src/pkg/config"
	"focus-helper/src/pkg/tts"
)

var texts = map[string]string{
	// fixed, so goboeing caches it after the first start
	"hello_prompt": "Good day, %username%. This is the tower. Cleared for takeoff.",
	// changes every minute; kept short so it is quick to synthesize
	"hello_time":     "Time is %time%.",
	"user_idle_back": "%username%, welcome back. Resume normal operations, and remember to pace yourself.",
}

// Text returns the English text for key, or "" if there is none.
func Text(key string) string { return texts[key] }

// LevelLabel turns an alert level id into words, e.g. time_critical -> "time critical".
func LevelLabel(level string) string {
	if level == "" {
		return "normal operation"
	}
	return strings.ReplaceAll(level, "_", " ")
}

// Date speaks a date like "December 13, 2026".
func Date(t time.Time) string { return t.Format("January 2, 2006") }

// Clock speaks a time like "5:05 PM".
func Clock(t time.Time) string { return t.Format("3:04 PM") }

// Duration speaks a duration like "2 hours 5 minutes 1 seconds".
func Duration(d time.Duration) string {
	h, m, s := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	switch {
	case h > 0:
		return fmt.Sprintf("%d hours %d minutes %d seconds", h, m, s)
	case m > 0:
		return fmt.Sprintf("%d minutes %d seconds", m, s)
	default:
		return fmt.Sprintf("%d seconds", s)
	}
}

// Say asks goboeing for the cockpit voice and plays it.
func Say(text string) error {
	dir := filepath.Join(config.GetUserConfigPath(), config.TEMP_AUDIO_DIR)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	path := filepath.Join(dir, fmt.Sprintf("%d_tower.wav", time.Now().UnixNano()))
	defer os.Remove(path)
	if err := tts.SynthesizeToFile(text, path); err != nil {
		return err
	}
	return audio.PlaySound(path, 1.0)
}
