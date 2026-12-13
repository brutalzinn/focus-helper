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
// Spelled out because the voice model misreads digits.
func Clock(t time.Time) string {
	h, m := t.Hour()%12, t.Minute()
	if h == 0 {
		h = 12
	}
	ampm := "AM"
	if t.Hour() >= 12 {
		ampm = "PM"
	}
	switch {
	case m == 0:
		return fmt.Sprintf("%s %s", number(h), ampm)
	case m < 10:
		return fmt.Sprintf("%s oh %s %s", number(h), number(m), ampm)
	default:
		return fmt.Sprintf("%s %s %s", number(h), number(m), ampm)
	}
}

var ones = []string{"zero", "one", "two", "three", "four", "five", "six", "seven", "eight", "nine",
	"ten", "eleven", "twelve", "thirteen", "fourteen", "fifteen", "sixteen", "seventeen", "eighteen", "nineteen"}
var tens = []string{"", "", "twenty", "thirty", "forty", "fifty"}

// number spells 0-59 in English words.
func number(n int) string {
	if n < 20 {
		return ones[n]
	}
	if n%10 == 0 {
		return tens[n/10]
	}
	return tens[n/10] + " " + ones[n%10]
}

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
