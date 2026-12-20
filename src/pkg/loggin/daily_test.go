package loggin

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestNextDailyClearSchedules2359(t *testing.T) {
	loc := time.UTC
	before := time.Date(2026, 12, 16, 12, 0, 0, 0, loc)
	want := time.Date(2026, 12, 16, 23, 59, 0, 0, loc)
	if got := NextDailyClear(before, loc); !got.Equal(want) {
		t.Fatalf("NextDailyClear(before) = %v, want %v", got, want)
	}
	at := time.Date(2026, 12, 16, 23, 59, 0, 0, loc)
	if got := NextDailyClear(at, loc); !got.Equal(want.AddDate(0, 0, 1)) {
		t.Fatalf("NextDailyClear(at 23:59) = %v, want next day 23:59", got)
	}
	after := time.Date(2026, 12, 16, 23, 59, 30, 0, loc)
	if got := NextDailyClear(after, loc); !got.Equal(want.AddDate(0, 0, 1)) {
		t.Fatalf("NextDailyClear(after) = %v, want next day 23:59", got)
	}
}

func TestNextDailyClearUsesConfiguredTimezone(t *testing.T) {
	loc, err := time.LoadLocation("America/Sao_Paulo")
	if err != nil {
		t.Skip(err)
	}
	now := time.Date(2026, 12, 17, 1, 0, 0, 0, time.UTC) // 22:00 in Sao Paulo
	want := time.Date(2026, 12, 16, 23, 59, 0, 0, loc)
	if got := NextDailyClear(now, loc); !got.Equal(want) {
		t.Fatalf("NextDailyClear = %v, want %v", got, want)
	}
}

func TestLogFilesIncludesFocusHelperLogs(t *testing.T) {
	dir := t.TempDir()
	hook := filepath.Join(dir, "hook.log")
	t.Setenv("FOCUSHELPER_HOOK_LOG", hook)
	got := LogFiles(filepath.Join(dir, "focushelper.log"))
	want := map[string]bool{
		filepath.Join(dir, "focushelper.log"): true,
		filepath.Join(dir, "stdout.log"):      true,
		hook:                                  true,
	}
	if len(got) != len(want) {
		t.Fatalf("LogFiles = %v, want %d files", got, len(want))
	}
	for _, path := range got {
		if !want[path] {
			t.Errorf("unexpected log file %q", path)
		}
	}
}

func TestClearLogFilesTruncatesExistingFiles(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "focushelper.log")
	b := filepath.Join(dir, "stdout.log")
	missing := filepath.Join(dir, "missing.log")
	if err := os.WriteFile(a, []byte("log a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(b, []byte("log b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ClearLogFiles([]string{a, b, missing}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{a, b} {
		info, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		if info.Size() != 0 {
			t.Errorf("%s still has %d bytes, want 0", path, info.Size())
		}
	}
}

func TestRunDailyLogClearStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	RunDailyLogClear(ctx, &wg, time.UTC, nil)
	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("RunDailyLogClear did not stop on context cancel")
	}
}
