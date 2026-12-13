package speech

import (
	"strings"
	"testing"
	"time"
)

func TestText_EnglishDefaults(t *testing.T) {
	for _, k := range []string{"hello_prompt", "hello_time", "user_idle_back"} {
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
