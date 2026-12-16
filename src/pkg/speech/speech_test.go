package speech

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestText_EnglishDefaults(t *testing.T) {
	for _, k := range []string{"hello_prompt", "hello_time", "user_idle_back", "hyperfocus_warning", "hyperfocus_time"} {
		if Text(k) == "" {
			t.Errorf("Text(%q) is empty", k)
		}
	}
	if Text("nope") != "" {
		t.Error("unknown key should be empty")
	}
	if strings.Contains(Text("hello_prompt"), "%time%") {
		t.Error("hello_prompt must stay cacheable (no time variable)")
	}
	if !strings.Contains(Text("hello_time"), "%time%") {
		t.Error("hello_time should contain the time variable")
	}
	if strings.Contains(Text("hyperfocus_warning"), "%time%") {
		t.Error("hyperfocus_warning must stay cacheable (no time variable)")
	}
	if !strings.Contains(Text("hyperfocus_time"), "%time%") {
		t.Error("hyperfocus_time should contain the time variable")
	}
}

func TestLevelLabel(t *testing.T) {
	cases := map[string]string{"time_critical": "time critical", "caution": "caution", "": "normal operation"}
	for in, want := range cases {
		if got := LevelLabel(in); got != want {
			t.Errorf("LevelLabel(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDateAndTime(t *testing.T) {
	ts := time.Date(2026, 12, 13, 17, 5, 0, 0, time.UTC)
	if got := Date(ts); got != "December 13, 2026" {
		t.Errorf("Date = %q", got)
	}
	if got := Clock(ts); got != "five oh five PM" {
		t.Errorf("Clock = %q", got)
	}
}

// The voice model misreads digits ("6:10" came out as "7:00"), so the clock is spoken in words.
func TestClockInWords(t *testing.T) {
	loc := time.UTC
	cases := map[string]string{
		"18:10": "six ten PM",
		"19:00": "seven PM",
		"00:45": "twelve forty five AM",
		"12:30": "twelve thirty PM",
		"09:59": "nine fifty nine AM",
	}
	for in, want := range cases {
		ts, _ := time.ParseInLocation("15:04", in, loc)
		if got := Clock(ts); got != want {
			t.Errorf("Clock(%s) = %q, want %q", in, got, want)
		}
	}
}

func TestRenderCachedReusesRenderedClip(t *testing.T) {
	t.Setenv("FOCUSHELPER_CONFIG_PATH", t.TempDir())
	calls := 0
	synth := func(path string) error {
		calls++
		return os.WriteFile(path, []byte("cached audio"), 0o644)
	}
	opts := Options{Engine: "goboeing", Rate: 0.85}

	first, err := renderCached(".wav", "Break time now.", opts, synth)
	if err != nil {
		t.Fatal(err)
	}
	second, err := renderCached(".wav", "Break time now.", opts, synth)
	if err != nil {
		t.Fatal(err)
	}
	if first != second {
		t.Errorf("cache paths differ: %q vs %q", first, second)
	}
	if calls != 1 {
		t.Errorf("synthesis ran %d times, want 1 (second should hit cache)", calls)
	}
	data, err := os.ReadFile(second)
	if err != nil || string(data) != "cached audio" {
		t.Fatalf("cached clip = %q err=%v", data, err)
	}

	if speechCacheKey(opts, "different text") == speechCacheKey(opts, "Break time now.") {
		t.Error("cache key ignored text")
	}
	otherRate := opts
	otherRate.Rate = 1.0
	if speechCacheKey(otherRate, "Break time now.") == speechCacheKey(opts, "Break time now.") {
		t.Error("cache key ignored rate")
	}
}

func TestSplitTextSentences(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"Warning. Focus time five minutes. Stop at the next safe point.", []string{"Warning.", "Focus time five minutes.", "Stop at the next safe point."}},
		{"  Break time now!  Stand up?  Step away.  ", []string{"Break time now!", "Stand up?", "Step away."}},
		{"One short phrase without punctuation", []string{"One short phrase without punctuation"}},
		{"", nil},
		{"   \n\t ", nil},
		{"A value 1.5 stays together. Then stop.", []string{"A value 1.5 stays together.", "Then stop."}},
		{"Wait... Take one slow breath.", []string{"Wait...", "Take one slow breath."}},
	}
	for _, c := range cases {
		got := SplitText(c.in)
		if len(got) != len(c.want) {
			t.Errorf("SplitText(%q) = %#v, want %#v", c.in, got, c.want)
			continue
		}
		for i := range got {
			if got[i] != c.want[i] {
				t.Errorf("SplitText(%q)[%d] = %q, want %q", c.in, i, got[i], c.want[i])
			}
		}
	}
}

func TestDuration(t *testing.T) {
	cases := map[time.Duration]string{
		45 * time.Second:                          "forty five seconds",
		3*time.Minute + 2*time.Second:             "three minutes two seconds",
		2*time.Hour + 5*time.Minute + time.Second: "two hours five minutes one second",
		time.Hour + time.Minute:                   "one hour one minute",
		90 * time.Minute:                          "one hour thirty minutes",
	}
	for d, want := range cases {
		if got := Duration(d); got != want {
			t.Errorf("Duration(%v) = %q, want %q", d, got, want)
		}
	}
}
