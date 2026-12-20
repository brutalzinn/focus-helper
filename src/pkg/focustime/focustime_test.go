package focustime

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestTrackerUpdatesActiveLineInPlaceAndTransitions(t *testing.T) {
	path := t.TempDir() + "/focus-time.txt"
	tracker, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)

	if err := tracker.Track(t0, "Claude: project", TagRelax); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Track(t0.Add(30*time.Second), "Claude: project", TagRelax); err != nil {
		t.Fatal(err)
	}
	recs := tracker.Records()
	if len(recs) != 1 {
		t.Fatalf("records after repeated tick = %d, want 1 (in-place update)", len(recs))
	}
	if !recs[0].Start.Equal(t0) || !recs[0].End.Equal(t0.Add(30*time.Second)) {
		t.Fatalf("active interval = %v .. %v", recs[0].Start, recs[0].End)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Count(string(raw), "\n"); lines != 1 {
		t.Fatalf("file has %d lines, want 1:\n%s", lines, raw)
	}

	// A state transition finalizes the old line and appends a new active line.
	if err := tracker.Track(t0.Add(time.Minute), "Claude: project", TagWorking); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Track(t0.Add(90*time.Second), "Claude: project", TagWorking); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Close(t0.Add(2 * time.Minute)); err != nil {
		t.Fatal(err)
	}
	recs = tracker.Records()
	if len(recs) != 2 {
		t.Fatalf("records after transition = %d, want 2", len(recs))
	}
	if recs[0].Tag != TagRelax || !recs[0].End.Equal(t0.Add(time.Minute)) {
		t.Fatalf("first record = %+v", recs[0])
	}
	if recs[1].Tag != TagWorking || !recs[1].Start.Equal(t0.Add(time.Minute)) || !recs[1].End.Equal(t0.Add(2*time.Minute)) {
		t.Fatalf("second record = %+v", recs[1])
	}

	raw, _ = os.ReadFile(path)
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) != 2 {
		t.Fatalf("file lines = %d, want 2:\n%s", len(lines), raw)
	}
	for _, line := range lines {
		fields := strings.Fields(line)
		if _, err := time.Parse(time.RFC3339, fields[0]); err != nil {
			t.Errorf("start timestamp %q is not RFC3339: %v", fields[0], err)
		}
		if _, err := time.Parse(time.RFC3339, fields[1]); err != nil {
			t.Errorf("end timestamp %q is not RFC3339: %v", fields[1], err)
		}
	}

	// Reopening preserves prior records.
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(reopened.Records()); got != 2 {
		t.Fatalf("reloaded records = %d, want 2", got)
	}
}

func TestTrackerPreservesSubjectWithSpaces(t *testing.T) {
	path := t.TempDir() + "/focus-time.txt"
	tracker, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t0 := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	if err := tracker.Track(t0, "Claude: my project", TagHiperfoco); err != nil {
		t.Fatal(err)
	}
	if err := tracker.Close(t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	recs := reopened.Records()
	if len(recs) != 1 || recs[0].Subject != "Claude: my project" || recs[0].Tag != TagHiperfoco {
		t.Fatalf("records = %+v", recs)
	}
}
