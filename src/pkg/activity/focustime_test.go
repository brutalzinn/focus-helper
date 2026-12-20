package activity

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"focus-helper/src/pkg/focustime"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/state"
)

func disableOptionalOpenTogg(t *testing.T) {
	t.Helper()
	t.Setenv("FOCUSHELPER_OPENTOGG_ENV", t.TempDir()+"/missing.env")
	for _, key := range []string{
		"FOCUSHELPER_OPENTOGG_URL", "FOCUSHELPER_OPENTOGG_TOKEN",
		"OPENTOGG_BASE_URL", "OPENTOGG_TOKEN", "BASE_URL", "TOKEN",
	} {
		t.Setenv(key, "")
	}
	opentogg.ResetDefaultClient()
}

func waitUntil(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// Requirement (a): focus-helper tracks through the plain-text file with zero
// plugins enabled, writes passive/human/hyperfocus state tags, ignores passive
// subject churn, and does not append rows on every activity tick.
func TestPlainTextTrackerEndToEndWithZeroPlugins(t *testing.T) {
	disableOptionalOpenTogg(t)
	clearPingActivity(t)
	t.Cleanup(ResetPings)
	origRobot := robot
	robot = &FakeRobot{X: 10, Y: 20}
	defer func() { robot = origRobot }()

	path := t.TempDir() + "/focus-time.txt"
	st := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			ProfileName:           "default",
			FocusTimeFile:         path,
			IdleTimeout:           models.Duration{Duration: 30 * time.Second},
			ActivityCheckRate:     models.Duration{Duration: 20 * time.Millisecond},
			HyperfocusMinDuration: models.Duration{Duration: time.Hour},
			PassiveActivity: models.PassiveActivityConfig{
				SubjectPatterns: []string{"qa-runner"},
			},
		},
	})
	st.StartUsage(time.Now())
	act := NewActivity(st)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go act.ActivityLoop(ctx, &wg)
	t.Cleanup(func() {
		cancel()
		wg.Wait()
	})

	before := time.Now().Add(-time.Second)
	PingWithKind("Claude: qa-runner", true)
	waitUntil(t, 3*time.Second, "passive #Relax record", func() bool {
		recs, err := focustime.ReadRecords(path)
		return err == nil && len(recs) == 1 && recs[0].Tag == focustime.TagRelax
	})
	// Burst of passive events with other subjects must not create new rows or
	// rename the active #Relax subject.
	PingWithKind("Claude: other-tool", true)
	PingWithKind("Claude: third-tool", true)
	time.Sleep(120 * time.Millisecond)
	recs, err := focustime.ReadRecords(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 || recs[0].Subject != "Claude: qa-runner" || recs[0].Tag != focustime.TagRelax {
		t.Fatalf("passive burst changed records: %+v", recs)
	}

	// Human activity promotes the interval to #Working with the human subject.
	PingWithKind("Claude: focus-helper", false)
	waitUntil(t, 3*time.Second, "#Working record", func() bool {
		recs, err := focustime.ReadRecords(path)
		return err == nil && len(recs) == 2 && recs[1].Tag == focustime.TagWorking && recs[1].Subject == "Claude: focus-helper"
	})
	// Hyperfocus threshold/state promotes the active interval to #Hiperfoco.
	st.Hyperfocus = &models.HyperfocusState{Level: "time_critical", StartTime: time.Now()}
	waitUntil(t, 3*time.Second, "#Hiperfoco record", func() bool {
		recs, err := focustime.ReadRecords(path)
		return err == nil && len(recs) == 3 && recs[2].Tag == focustime.TagHiperfoco
	})
	time.Sleep(100 * time.Millisecond) // let several more 20ms ticks refresh the active line

	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("activity loop did not stop")
	}
	after := time.Now().Add(time.Second)

	recs, err = focustime.ReadRecords(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 {
		t.Fatalf("records = %d, want exactly 3 (no per-tick duplicate rows): %+v", len(recs), recs)
	}
	wantTags := []string{focustime.TagRelax, focustime.TagWorking, focustime.TagHiperfoco}
	for i, r := range recs {
		if r.Tag != wantTags[i] {
			t.Errorf("record %d tag = %q, want %q", i, r.Tag, wantTags[i])
		}
		if r.Start.Before(before.Truncate(time.Second)) || r.Start.After(after) {
			t.Errorf("record %d start %v outside test window", i, r.Start)
		}
		if r.End.Before(r.Start) || r.End.After(after) {
			t.Errorf("record %d end %v invalid", i, r.End)
		}
		if i > 0 && r.Start.Before(recs[i-1].Start) {
			t.Errorf("record %d starts before previous", i)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			t.Fatalf("malformed line %q", line)
		}
		if _, err := time.Parse(time.RFC3339, fields[0]); err != nil {
			t.Errorf("line start %q not RFC3339: %v", fields[0], err)
		}
		if _, err := time.Parse(time.RFC3339, fields[1]); err != nil {
			t.Errorf("line end %q not RFC3339: %v", fields[1], err)
		}
	}
}

func TestOfflineOpenToggDoesNotBlockLocalTracking(t *testing.T) {
	clearPingActivity(t)
	t.Cleanup(ResetPings)
	origRobot := robot
	robot = &FakeRobot{X: 10, Y: 20}
	defer func() { robot = origRobot }()
	t.Setenv("FOCUSHELPER_OPENTOGG_ENV", t.TempDir()+"/missing.env")
	t.Setenv("FOCUSHELPER_OPENTOGG_URL", "http://127.0.0.1:1/api/v1")
	t.Setenv("FOCUSHELPER_OPENTOGG_TOKEN", "offline-token")
	opentogg.ResetDefaultClient()

	path := t.TempDir() + "/focus-time.txt"
	st := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			FocusTimeFile:         path,
			IdleTimeout:           models.Duration{Duration: 30 * time.Second},
			ActivityCheckRate:     models.Duration{Duration: 20 * time.Millisecond},
			HyperfocusMinDuration: models.Duration{Duration: time.Hour},
		},
	})
	st.StartUsage(time.Now())
	act := NewActivity(st)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go act.ActivityLoop(ctx, &wg)
	t.Cleanup(func() {
		cancel()
		wg.Wait()
	})
	PingWithKind("Claude: offline-sink", true)
	waitUntil(t, 3*time.Second, "local file while OpenTogg offline", func() bool {
		recs, err := focustime.ReadRecords(path)
		return err == nil && len(recs) == 1 && recs[0].Tag == focustime.TagRelax
	})
	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("activity loop blocked on offline OpenTogg")
	}
}

func TestIdleCutoffFinalizesAtLastActivityPlusTimeout(t *testing.T) {
	disableOptionalOpenTogg(t)
	path := t.TempDir() + "/focus-time.txt"
	cfg := &models.Config{
		FocusTimeFile: path,
		IdleTimeout:   models.Duration{Duration: 10 * time.Minute},
	}
	st := state.NewAppState(state.AppStateDependencies{AppConfig: cfg})
	now := time.Now().UTC().Truncate(time.Second)
	lastHuman := now.Add(-30 * time.Minute)
	st.LastHumanActivityTime = lastHuman
	st.LastActivityTime = now.Add(-time.Minute)

	act := &Activity{
		appState:           st,
		hyperfocusDetector: NewHyperfocusDetector(st),
		tracker:            mustOpenTracker(t, path),
		activitySubject:    "Programming",
		activityKind:       "human",
		activityTag:        focustime.TagWorking,
		activitySince:      lastHuman,
	}
	if err := act.tracker.Track(lastHuman, "Programming", focustime.TagWorking); err != nil {
		t.Fatal(err)
	}
	act.flushActivity(now)

	recs, err := focustime.ReadRecords(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 1 {
		t.Fatalf("records = %d, want 1", len(recs))
	}
	wantEnd := lastHuman.Add(10 * time.Minute)
	if !recs[0].End.Equal(wantEnd) {
		t.Fatalf("finalized end = %v, want idle cutoff %v (not now=%v)", recs[0].End, wantEnd, now)
	}

	// Passive intervals use last_activity for their cutoff.
	st.LastActivityTime = now.Add(-25 * time.Minute)
	act.activitySubject = "Claude: qa-runner"
	act.activityKind = "passive"
	act.activityTag = focustime.TagRelax
	act.activitySince = now.Add(-40 * time.Minute)
	if err := act.tracker.Track(act.activitySince, act.activitySubject, act.activityTag); err != nil {
		t.Fatal(err)
	}
	act.flushActivity(now)
	recs, _ = focustime.ReadRecords(path)
	if len(recs) != 2 {
		t.Fatalf("records = %d, want 2", len(recs))
	}
	wantPassiveEnd := st.LastActivityTime.Add(10 * time.Minute)
	if !recs[1].End.Equal(wantPassiveEnd) {
		t.Fatalf("passive finalized end = %v, want %v", recs[1].End, wantPassiveEnd)
	}
}

func mustOpenTracker(t *testing.T, path string) *focustime.Tracker {
	t.Helper()
	tracker, err := focustime.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return tracker
}
