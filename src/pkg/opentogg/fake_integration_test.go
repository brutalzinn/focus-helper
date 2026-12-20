package opentogg_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"focus-helper/src/pkg/activity"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/panel"
	"focus-helper/src/pkg/state"
)

type fakeOpenToggEntry struct {
	ID          int64            `json:"id"`
	ExternalID  string           `json:"external_id"`
	Description string           `json:"description"`
	StartedAt   string           `json:"started_at"`
	StoppedAt   string           `json:"stopped_at"`
	Vector      *opentogg.Vector `json:"vector"`
	Tags        []opentogg.Tag   `json:"tags"`
}

type fakeOpenToggState struct {
	mu      sync.Mutex
	nextID  int64
	entries []fakeOpenToggEntry
	imports int
	puts    int
}

func (s *fakeOpenToggState) snapshot() (entries []fakeOpenToggEntry, imports, puts int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	entries = append([]fakeOpenToggEntry(nil), s.entries...)
	return entries, s.imports, s.puts
}

func newFakeOpenToggServer(t *testing.T) (*httptest.Server, *fakeOpenToggState) {
	t.Helper()
	st := &fakeOpenToggState{}
	vector := opentogg.Vector{ExternalID: "vec-focus", Name: "Focus Helper", Color: "#6B7280"}
	tags := []opentogg.Tag{
		{ExternalID: "tag-hiper", Name: "Hiperfoco"},
		{ExternalID: "tag-working", Name: "Working"},
		{ExternalID: "tag-relax", Name: "Relax"},
	}
	tagByID := map[string]opentogg.Tag{}
	for _, tag := range tags {
		tagByID[tag.ExternalID] = tag
	}

	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer fake-token" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/vectors":
			writeJSON(w, map[string]any{"data": []opentogg.Vector{vector}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tags":
			writeJSON(w, map[string]any{"data": tags})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/import":
			var body struct {
				TimeEntries []struct {
					Description      string   `json:"description"`
					VectorExternalID string   `json:"vector_external_id"`
					TagExternalIDs   []string `json:"tag_external_ids"`
					StartedAt        string   `json:"started_at"`
					StoppedAt        string   `json:"stopped_at"`
				} `json:"time_entries"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			st.mu.Lock()
			for _, item := range body.TimeEntries {
				st.nextID++
				entryTags := make([]opentogg.Tag, 0, len(item.TagExternalIDs))
				for _, id := range item.TagExternalIDs {
					if tag, ok := tagByID[id]; ok {
						entryTags = append(entryTags, tag)
					}
				}
				entry := fakeOpenToggEntry{
					ID:          st.nextID,
					ExternalID:  "generated-" + strconv.FormatInt(st.nextID, 10),
					Description: item.Description,
					StartedAt:   item.StartedAt,
					StoppedAt:   item.StoppedAt,
					Vector:      &vector,
					Tags:        entryTags,
				}
				st.entries = append(st.entries, entry)
				st.imports++
			}
			st.mu.Unlock()
			writeJSON(w, map[string]string{"message": "ok"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/time-entries":
			entries, _, _ := st.snapshot()
			// Newest first, like the real OpenTogg API.
			for i, j := 0, len(entries)-1; i < j; i, j = i+1, j-1 {
				entries[i], entries[j] = entries[j], entries[i]
			}
			if entries == nil {
				entries = []fakeOpenToggEntry{}
			}
			writeJSON(w, map[string]any{"data": entries, "current_page": 1, "last_page": 1})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/time-entries/"):
			externalID := strings.TrimPrefix(r.URL.Path, "/api/v1/time-entries/")
			var body struct {
				Description string   `json:"description"`
				VectorID    string   `json:"vector_id"`
				TagIDs      []string `json:"tag_ids"`
				StartedAt   string   `json:"started_at"`
				StoppedAt   string   `json:"stopped_at"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			st.mu.Lock()
			found := false
			for i := range st.entries {
				if st.entries[i].ExternalID != externalID {
					continue
				}
				found = true
				st.entries[i].Description = body.Description
				st.entries[i].StartedAt = body.StartedAt
				st.entries[i].StoppedAt = body.StoppedAt
				if body.VectorID == vector.ExternalID {
					v := vector
					st.entries[i].Vector = &v
				}
				st.entries[i].Tags = nil
				for _, id := range body.TagIDs {
					if tag, ok := tagByID[id]; ok {
						st.entries[i].Tags = append(st.entries[i].Tags, tag)
					}
				}
				st.puts++
				break
			}
			st.mu.Unlock()
			if !found {
				http.Error(w, "not found", http.StatusNotFound)
				return
			}
			writeJSON(w, map[string]any{"data": map[string]string{"external_id": externalID}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, st
}

func waitFor(t *testing.T, timeout time.Duration, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

// Requirement (b): OpenTogg is an optional sink. While enabled, activity ticks
// update one entry via PUT instead of inflating it with repeated POSTs; when
// unreachable/disabled core tracking in the local file remains unaffected.
func TestFakeOpenToggOptionalActivitySinkDoesNotInflateEntries(t *testing.T) {
	srv, st := newFakeOpenToggServer(t)
	t.Setenv("FOCUSHELPER_OPENTOGG_ENV", t.TempDir()+"/missing.env")
	t.Setenv("FOCUSHELPER_OPENTOGG_URL", srv.URL+"/api/v1")
	t.Setenv("FOCUSHELPER_OPENTOGG_TOKEN", "fake-token")
	opentogg.ResetDefaultClient()

	path := t.TempDir() + "/focus-time.txt"
	app := state.NewAppState(state.AppStateDependencies{
		AppConfig: &models.Config{
			FocusTimeFile:         path,
			IdleTimeout:           models.Duration{Duration: 30 * time.Second},
			ActivityCheckRate:     models.Duration{Duration: 20 * time.Millisecond},
			HyperfocusMinDuration: models.Duration{Duration: time.Hour},
			AlertLevels:           nil,
		},
	})
	app.StartUsage(time.Now())
	activity.ResetPings()
	t.Cleanup(activity.ResetPings)
	monitor := activity.NewActivity(app)

	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Add(1)
	go monitor.ActivityLoop(ctx, &wg)
	stopLoop := func() {
		cancel()
		done := make(chan struct{})
		go func() { wg.Wait(); close(done) }()
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	t.Cleanup(stopLoop)

	activity.PingWithKind("Claude: passive-sink", true)
	deadline := time.Now().Add(4 * time.Second)
	for {
		entries, imports, puts := st.snapshot()
		if imports == 1 && len(entries) == 1 && puts >= 1 &&
			strings.Contains(entryTagNames(entries[0]), "Relax") {
			break
		}
		if !time.Now().Before(deadline) {
			var tags []string
			for _, e := range entries {
				tags = append(tags, e.Description+":"+entryTagNames(e))
			}
			t.Fatalf("timed out waiting for single Relax entry: imports=%d puts=%d entries=%d %v", imports, puts, len(entries), tags)
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, importsBefore, putsBefore := st.snapshot()
	time.Sleep(150 * time.Millisecond) // several more ticks
	entries, imports, puts := st.snapshot()
	if imports != importsBefore || len(entries) != 1 {
		t.Fatalf("ticks inflated entries: imports=%d (was %d) entries=%d", imports, importsBefore, len(entries))
	}
	if puts <= putsBefore {
		t.Fatalf("ticks did not update existing entry via PUT: puts=%d (was %d)", puts, putsBefore)
	}

	activity.PingWithKind("Claude: human-sink", false)
	waitFor(t, 4*time.Second, "Working entry", func() bool {
		entries, imports, _ := st.snapshot()
		return imports == 2 && len(entries) == 2 &&
			strings.Contains(entryTagNames(entries[1]), "Working")
	})
	time.Sleep(100 * time.Millisecond)
	entries, imports, _ = st.snapshot()
	if imports != 2 || len(entries) != 2 {
		t.Fatalf("human ticks inflated entries: imports=%d entries=%d", imports, len(entries))
	}

	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("activity loop did not stop")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("local focus-time file missing while OpenTogg sink active: %v", err)
	}
}

func entryTagNames(entry fakeOpenToggEntry) string {
	names := make([]string, 0, len(entry.Tags))
	for _, tag := range entry.Tags {
		names = append(names, tag.Name)
	}
	return strings.Join(names, ",")
}

func TestFakeOpenToggHyperfocusWindowEndToEndWithPanel(t *testing.T) {
	srv, st := newFakeOpenToggServer(t)
	t.Setenv("FOCUSHELPER_OPENTOGG_ENV", t.TempDir()+"/missing.env")
	t.Setenv("FOCUSHELPER_OPENTOGG_URL", srv.URL+"/api/v1")
	t.Setenv("FOCUSHELPER_OPENTOGG_TOKEN", "fake-token")
	opentogg.ResetDefaultClient()

	app := state.NewAppState(state.AppStateDependencies{AppConfig: &models.Config{}})
	app.SetSubject("Claude: fake-project")

	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	activity.RegisterHyperfocusWindow(app, "advisory", start)
	waitFor(t, 3*time.Second, "window creation in fake OpenTogg", func() bool {
		entries, imports, _ := st.snapshot()
		return imports == 1 && len(entries) == 1
	})

	entries, imports, puts := st.snapshot()
	if imports != 1 || puts != 0 || len(entries) != 1 {
		t.Fatalf("after start: imports=%d puts=%d entries=%d", imports, puts, len(entries))
	}
	entry := entries[0]
	if !strings.Contains(entry.Description, "Hyperfocus (advisory)") || !strings.Contains(entry.Description, "Claude: fake-project") {
		t.Fatalf("start description = %q", entry.Description)
	}
	if entry.StartedAt != "2026-12-16T10:00:00Z" || entry.StoppedAt != "2026-12-16T10:00:00Z" {
		t.Fatalf("start window = %s .. %s", entry.StartedAt, entry.StoppedAt)
	}
	if entry.Vector == nil || entry.Vector.Name != "Focus Helper" {
		t.Fatalf("vector = %+v, want Focus Helper", entry.Vector)
	}
	tagNames := make([]string, 0, len(entry.Tags))
	for _, tag := range entry.Tags {
		tagNames = append(tagNames, tag.Name)
	}
	if got := strings.Join(tagNames, ","); got != "Hiperfoco,Working" {
		t.Fatalf("tags = %q, want Hiperfoco,Working", got)
	}

	// A second alert in the same hyperfocus window updates the existing entry
	// instead of creating another one.
	activity.RegisterHyperfocusWindow(app, "warning", start.Add(10*time.Minute))
	waitFor(t, 3*time.Second, "window update in fake OpenTogg", func() bool {
		entries, imports, puts := st.snapshot()
		return imports == 1 && puts == 1 && len(entries) == 1 &&
			strings.Contains(entries[0].Description, "Hyperfocus (warning)") &&
			entries[0].StoppedAt == "2026-12-16T10:10:00Z"
	})

	// Closing finalizes the same entry with the full window duration.
	end := start.Add(20 * time.Minute)
	activity.CloseHyperfocusWindow(app, end)
	waitFor(t, 3*time.Second, "window close in fake OpenTogg", func() bool {
		entries, imports, puts := st.snapshot()
		return imports == 1 && puts == 2 && len(entries) == 1 && entries[0].StoppedAt == "2026-12-16T10:20:00Z"
	})

	entries, imports, puts = st.snapshot()
	if imports != 1 || puts != 2 || len(entries) != 1 {
		t.Fatalf("after close: imports=%d puts=%d entries=%d", imports, puts, len(entries))
	}
	final := entries[0]
	wantDesc := "Hyperfocus (warning) · Claude: fake-project · 20m0s"
	if final.Description != wantDesc {
		t.Fatalf("final description = %q, want %q", final.Description, wantDesc)
	}
	if final.StartedAt != "2026-12-16T10:00:00Z" || final.StoppedAt != "2026-12-16T10:20:00Z" {
		t.Fatalf("final window = %s .. %s", final.StartedAt, final.StoppedAt)
	}

	// The local web panel reads the same fake API and shows the fake entry,
	// including CSV export of the finalized hyperfocus window.
	client := opentogg.NewClient(opentogg.LoadConfig())
	h := panel.NewHandlerWithClient(app, client)

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/entries", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("panel /api/entries status = %d body=%s", rec.Code, rec.Body.String())
	}
	var entriesResp struct {
		Count   int                  `json:"count"`
		Entries []opentogg.TimeEntry `json:"entries"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &entriesResp); err != nil {
		t.Fatal(err)
	}
	if entriesResp.Count != 1 || len(entriesResp.Entries) != 1 {
		t.Fatalf("panel entries count=%d entries=%d", entriesResp.Count, len(entriesResp.Entries))
	}
	shown := entriesResp.Entries[0]
	if shown.Description != wantDesc || shown.Vector == nil || shown.Vector.Name != "Focus Helper" || len(shown.Tags) != 2 {
		t.Fatalf("panel entry = %+v", shown)
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/export?format=csv", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("panel csv export status = %d body=%s", rec.Code, rec.Body.String())
	}
	csv := rec.Body.String()
	for _, want := range []string{wantDesc, "Focus Helper", "Hiperfoco Working", "2026-12-16T10:00:00Z", "2026-12-16T10:20:00Z", "1200"} {
		if !strings.Contains(csv, want) {
			t.Errorf("csv export missing %q:\n%s", want, csv)
		}
	}
}
