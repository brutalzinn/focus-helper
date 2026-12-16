// Package speech holds the tower's English texts and speaks through goboeing.
package speech

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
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
	"hello_time":         "Time is %time%.",
	"user_idle_back":     "%username%, welcome back. Resume normal operations, and remember to pace yourself.",
	"hyperfocus_warning": "Windshear ahead. Autopilot on.",
	"hyperfocus_time":    "Time is %time%.",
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

// SplitText breaks speech into sentence-sized phrases so TTS can render and
// play short clips separately. It keeps punctuation and never drops text.
func SplitText(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	isSpace := func(c byte) bool { return c == ' ' || c == '\n' || c == '\t' || c == '\r' }
	var phrases []string
	start := 0
	for i := 0; i < len(text); {
		c := text[i]
		if c == '.' || c == '!' || c == '?' {
			j := i
			for j < len(text) && (text[j] == '.' || text[j] == '!' || text[j] == '?') {
				j++
			}
			if j == len(text) || isSpace(text[j]) {
				if phrase := strings.TrimSpace(text[start:j]); phrase != "" {
					phrases = append(phrases, phrase)
				}
				i = j
				for i < len(text) && isSpace(text[i]) {
					i++
				}
				start = i
				continue
			}
			i = j
			continue
		}
		i++
	}
	if rest := strings.TrimSpace(text[start:]); rest != "" {
		phrases = append(phrases, rest)
	}
	return phrases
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
	return SayOptions(text, Options{})
}

// Options controls one spoken alert. Zero values mean normal speed and full
// clip volume.
type Options struct {
	Engine string  // goboeing (default) or say (macOS /usr/bin/say)
	Voice  string  // used by say
	Rate   float32 // 1.0 = normal
	Volume float64 // 0..1 clip volume; other audio is ducked during playback
}

// SayOptions speaks text with profile/action overrides and falls back to
// /usr/bin/say on macOS when goboeing is unavailable. Direct exec of say and
// afplay avoids Apple Events and automation prompts.
func SayOptions(text string, opts Options) error {
	if opts.Volume <= 0 {
		opts.Volume = 1.0
	}
	if opts.Rate <= 0 {
		opts.Rate = 1.0
	}

	if strings.EqualFold(opts.Engine, "say") {
		return sayWithAfplay(text, opts)
	}

	path, engineErr := renderCached(".wav", text, opts, func(tmp string) error {
		return tts.SynthesizeToFileWithSpeed(text, tmp, opts.Rate)
	})
	if engineErr == nil {
		return audio.PlaySound(path, opts.Volume)
	}
	if runtime.GOOS != "darwin" {
		return engineErr
	}
	log.Printf("goboeing unavailable, falling back to /usr/bin/say: %v", engineErr)
	return sayWithAfplay(text, opts)
}

// renderCached returns a persistent clip for text/options. The synthesis
// callback runs only on a cache miss, so repeated profile actions play the
// cached voice without calling goboeing or /usr/bin/say again.
func renderCached(ext, text string, opts Options, synthesize func(tmpPath string) error) (string, error) {
	key := speechCacheKey(opts, text)
	cacheDir := filepath.Join(config.GetUserConfigPath(), config.TTS_CACHE_DIR)
	if err := os.MkdirAll(cacheDir, 0o755); err != nil {
		return "", err
	}
	cachePath := filepath.Join(cacheDir, key+ext)
	if info, err := os.Stat(cachePath); err == nil && info.Size() > 0 {
		log.Printf("TTS cache hit: %s", filepath.Base(cachePath))
		return cachePath, nil
	}

	tempDir := filepath.Join(config.GetUserConfigPath(), config.TEMP_AUDIO_DIR)
	if err := os.MkdirAll(tempDir, 0o755); err != nil {
		return "", err
	}
	tmpPath := filepath.Join(tempDir, fmt.Sprintf("%d_tts%s", time.Now().UnixNano(), ext))
	if err := synthesize(tmpPath); err != nil {
		_ = os.Remove(tmpPath)
		return "", err
	}
	if err := os.Rename(tmpPath, cachePath); err != nil {
		if info, statErr := os.Stat(cachePath); statErr == nil && info.Size() > 0 {
			_ = os.Remove(tmpPath)
			return cachePath, nil
		}
		_ = os.Remove(tmpPath)
		return "", fmt.Errorf("store TTS cache: %w", err)
	}
	log.Printf("TTS cached: %s", filepath.Base(cachePath))
	return cachePath, nil
}

func speechCacheKey(opts Options, text string) string {
	engine := strings.ToLower(strings.TrimSpace(opts.Engine))
	if engine == "" {
		engine = "goboeing"
	}
	h := sha256.Sum256([]byte(fmt.Sprintf("v1\x00%s\x00%s\x00%.4f\x00%s", engine, opts.Voice, opts.Rate, text)))
	return hex.EncodeToString(h[:])
}

// sayWithAfplay renders with /usr/bin/say, then plays with /usr/bin/afplay so
// the clip volume can be applied; audio ducking happens in audio.PlaySound.
func sayWithAfplay(text string, opts Options) error {
	if runtime.GOOS != "darwin" {
		return fmt.Errorf("the say speech engine is only available on macOS")
	}

	wpm := int(180 * opts.Rate)
	if wpm < 80 {
		wpm = 80
	}
	if wpm > 300 {
		wpm = 300
	}
	sayOpts := opts
	sayOpts.Engine = "say"
	path, err := renderCached(".aiff", text, sayOpts, func(tmpPath string) error {
		args := []string{"-r", strconv.Itoa(wpm), "-o", tmpPath}
		if opts.Voice != "" {
			args = append(args, "-v", opts.Voice)
		}
		args = append(args, "--", text)
		ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
		defer cancel()
		if out, err := exec.CommandContext(ctx, "/usr/bin/say", args...).CombinedOutput(); err != nil {
			return fmt.Errorf("/usr/bin/say failed: %w: %s", err, strings.TrimSpace(string(out)))
		}
		return nil
	})
	if err != nil {
		return err
	}
	return audio.PlaySound(path, opts.Volume)
}
