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
var tens = []string{"", "", "twenty", "thirty", "forty", "fifty", "sixty", "seventy", "eighty", "ninety"}

// Duration speaks a duration in words, e.g. "two hours five minutes one second".
// Zero parts are skipped.
func Duration(d time.Duration) string {
	h, m, sec := int(d.Hours()), int(d.Minutes())%60, int(d.Seconds())%60
	var parts []string
	if h > 0 {
		parts = append(parts, unit(h, "hour"))
	}
	if m > 0 {
		parts = append(parts, unit(m, "minute"))
	}
	if sec > 0 || len(parts) == 0 {
		parts = append(parts, unit(sec, "second"))
	}
	return strings.Join(parts, " ")
}

func unit(n int, name string) string {
	if n == 1 {
		return "one " + name
	}
	return number(n) + " " + name + "s"
}

// number spells 0-99 in English words.
func number(n int) string {
	if n >= 100 {
		return fmt.Sprint(n)
	}
	if n < 20 {
		return ones[n]
	}
	if n%10 == 0 {
		return tens[n/10]
	}
	return tens[n/10] + " " + ones[n%10]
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
