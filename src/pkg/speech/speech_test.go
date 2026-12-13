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
	if got := Clock(ts); got != "5:05 PM" {
		t.Errorf("Clock = %q", got)
	}
}

func TestDuration(t *testing.T) {
	cases := map[time.Duration]string{
		45 * time.Second:                          "45 seconds",
		3*time.Minute + 2*time.Second:             "3 minutes 2 seconds",
		2*time.Hour + 5*time.Minute + time.Second: "2 hours 5 minutes 1 seconds",
	}
	for d, want := range cases {
		if got := Duration(d); got != want {
			t.Errorf("Duration(%v) = %q, want %q", d, got, want)
		}
	}
}
