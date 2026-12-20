package activity

import (
	"testing"
	"time"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/state"
)

func TestHyperfocusWindowStartsUpdatesAndCloses(t *testing.T) {
	origEnqueue := enqueueHyperfocusWindow
	origEnabled := hyperfocusWindowEnabled
	var updates []struct {
		key, subject, level string
		start, end          time.Time
		tags                []string
	}
	enqueueHyperfocusWindow = func(key string, start, end time.Time, subject, level string, tags []string) {
		updates = append(updates, struct {
			key, subject, level string
			start, end          time.Time
			tags                []string
		}{key, subject, level, start, end, tags})
	}
	hyperfocusWindowEnabled = func() bool { return true }
	defer func() {
		enqueueHyperfocusWindow = origEnqueue
		hyperfocusWindowEnabled = origEnabled
		currentHyperfocusWindow.mu.Lock()
		currentHyperfocusWindow.active = false
		currentHyperfocusWindow.key = ""
		currentHyperfocusWindow.start = time.Time{}
		currentHyperfocusWindow.subject = ""
		currentHyperfocusWindow.level = ""
		currentHyperfocusWindow.mu.Unlock()
	}()

	app := state.NewAppState(state.AppStateDependencies{AppConfig: &models.Config{}})
	app.SetSubject("Claude: focus-helper")
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)

	RegisterHyperfocusWindow(app, "hyperfocus", t0)
	RegisterHyperfocusWindow(app, "warning", t0.Add(10*time.Minute))
	CloseHyperfocusWindow(app, t0.Add(20*time.Minute))

	if len(updates) != 3 {
		t.Fatalf("updates = %d, want 3: %+v", len(updates), updates)
	}
	if updates[0].key == "" || updates[0].key != updates[1].key || updates[1].key != updates[2].key {
		t.Fatalf("window key changed: %+v", updates)
	}
	if !updates[0].start.Equal(t0) || !updates[2].start.Equal(t0) {
		t.Fatalf("window start changed: %+v", updates)
	}
	if !updates[0].end.Equal(t0) || !updates[1].end.Equal(t0.Add(10*time.Minute)) || !updates[2].end.Equal(t0.Add(20*time.Minute)) {
		t.Fatalf("window ends wrong: %+v", updates)
	}
	if updates[1].level != "warning" || updates[2].level != "warning" {
		t.Fatalf("levels wrong: %+v", updates)
	}
	for _, u := range updates {
		hasHiperfoco, hasWorking := false, false
		for _, tag := range u.tags {
			hasHiperfoco = hasHiperfoco || tag == opentogg.TagHiperfoco
			hasWorking = hasWorking || tag == opentogg.TagWorking
		}
		if !hasHiperfoco || !hasWorking {
			t.Fatalf("tags = %v, want Hiperfoco and Working", u.tags)
		}
	}
}

func TestHyperfocusWindowSkipsZeroDurationGeneralUse(t *testing.T) {
	origEnqueue := enqueueHyperfocusWindow
	origEnabled := hyperfocusWindowEnabled
	var updates int
	enqueueHyperfocusWindow = func(string, time.Time, time.Time, string, string, []string) { updates++ }
	hyperfocusWindowEnabled = func() bool { return true }
	defer func() {
		enqueueHyperfocusWindow = origEnqueue
		hyperfocusWindowEnabled = origEnabled
		currentHyperfocusWindow.mu.Lock()
		currentHyperfocusWindow.active = false
		currentHyperfocusWindow.key = ""
		currentHyperfocusWindow.start = time.Time{}
		currentHyperfocusWindow.subject = ""
		currentHyperfocusWindow.level = ""
		currentHyperfocusWindow.mu.Unlock()
	}()

	app := state.NewAppState(state.AppStateDependencies{AppConfig: &models.Config{}})
	t0 := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	RegisterHyperfocusWindow(app, "time_critical", t0)
	RegisterHyperfocusWindow(app, "time_critical", t0)
	if updates != 0 {
		t.Fatalf("zero-duration General Use hyperfocus window enqueued %d updates", updates)
	}
	// Once a real duration exists (the matching close), it is kept in OpenTogg.
	CloseHyperfocusWindow(app, t0.Add(time.Minute))
	if updates != 1 {
		t.Fatalf("closed General Use window enqueued %d updates, want 1", updates)
	}
}
