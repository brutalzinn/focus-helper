package opentogg

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestRequireConfigRejectsMissingConfig(t *testing.T) {
	t.Setenv("FOCUSHELPER_OPENTOGG_ENV", t.TempDir()+"/missing.env")
	for _, key := range []string{
		"FOCUSHELPER_OPENTOGG_URL", "FOCUSHELPER_OPENTOGG_TOKEN",
		"OPENTOGG_BASE_URL", "OPENTOGG_TOKEN", "BASE_URL", "TOKEN",
	} {
		t.Setenv(key, "")
	}
	if _, err := RequireConfig(); err == nil {
		t.Fatal("RequireConfig() succeeded without OpenTogg configuration")
	}
	t.Setenv("FOCUSHELPER_OPENTOGG_URL", "http://localhost:9/api/v1")
	t.Setenv("FOCUSHELPER_OPENTOGG_TOKEN", "token")
	if cfg, err := RequireConfig(); err != nil || !cfg.Enabled() {
		t.Fatalf("RequireConfig() = %+v, %v", cfg, err)
	}
}

func TestZeroDurationGeneralUseEntriesAreSkipped(t *testing.T) {
	var requests int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		http.Error(w, "unexpected request", http.StatusInternalServerError)
	}))
	defer srv.Close()
	c := NewClient(Config{BaseURL: srv.URL + "/api/v1", Token: "test", VectorName: "Focus Helper", TagName: "Hiperfoco"})
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	for _, subject := range []string{"", "General Use", "general use"} {
		m := Moment{Subject: subject, StartedAt: start, EndedAt: start}
		if err := c.RegisterMoment(context.Background(), m); err != nil {
			t.Fatalf("RegisterMoment(%q) = %v", subject, err)
		}
		if err := c.RegisterHyperfocusWindow(context.Background(), "win-"+subject, Moment{
			Subject: subject, StartedAt: start, EndedAt: start, Level: "time_critical",
		}); err != nil {
			t.Fatalf("RegisterHyperfocusWindow(%q) = %v", subject, err)
		}
	}
	if requests != 0 {
		t.Fatalf("zero-duration General Use entries made %d OpenTogg requests, want 0", requests)
	}
}

type fakeActivityEntry struct {
	ID          int64     `json:"id"`
	ExternalID  string    `json:"external_id"`
	Description string    `json:"description"`
	StartedAt   string    `json:"started_at"`
	StoppedAt   string    `json:"stopped_at"`
	Vector      *Vector   `json:"vector"`
	Tags        []Tag     `json:"tags"`
	values      time.Time `json:"-"`
	stop        time.Time `json:"-"`
}

func newFakeActivityServer(t *testing.T) (*httptest.Server, *[]map[string]any, *int, *int) {
	t.Helper()
	var mu sync.Mutex
	var entries []*fakeActivityEntry
	var imports, puts int
	nextID := int64(0)
	vector := Vector{ExternalID: "vec-focus", Name: "Focus Helper", Color: "#6B7280"}
	tags := []Tag{{ExternalID: "tag-hiper", Name: "Hiperfoco"}, {ExternalID: "tag-working", Name: "Working"}}
	writeJSON := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(v)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/vectors":
			writeJSON(w, map[string]any{"data": []Vector{vector}})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/tags":
			writeJSON(w, map[string]any{"data": tags})
		case r.Method == http.MethodPost && r.URL.Path == "/api/v1/import":
			var body struct {
				TimeEntries []struct {
					Description string   `json:"description"`
					StartedAt   string   `json:"started_at"`
					StoppedAt   string   `json:"stopped_at"`
					TagIDs      []string `json:"tag_external_ids"`
				} `json:"time_entries"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			mu.Lock()
			for _, item := range body.TimeEntries {
				nextID++
				e := &fakeActivityEntry{
					ID: nextID, ExternalID: "ext-" + strconv.FormatInt(nextID, 10),
					Description: item.Description, StartedAt: item.StartedAt, StoppedAt: item.StoppedAt,
					Vector: &vector,
				}
				for _, id := range item.TagIDs {
					for _, tag := range tags {
						if tag.ExternalID == id {
							e.Tags = append(e.Tags, tag)
						}
					}
				}
				entries = append(entries, e)
				imports++
			}
			mu.Unlock()
			writeJSON(w, map[string]string{"message": "ok"})
		case r.Method == http.MethodGet && r.URL.Path == "/api/v1/time-entries":
			mu.Lock()
			out := make([]fakeActivityEntry, 0, len(entries))
			for i := len(entries) - 1; i >= 0; i-- {
				out = append(out, *entries[i])
			}
			mu.Unlock()
			writeJSON(w, map[string]any{"data": out, "current_page": 1, "last_page": 1})
		case r.Method == http.MethodPut && strings.HasPrefix(r.URL.Path, "/api/v1/time-entries/"):
			externalID := strings.TrimPrefix(r.URL.Path, "/api/v1/time-entries/")
			var body struct {
				Description string   `json:"description"`
				StartedAt   string   `json:"started_at"`
				StoppedAt   string   `json:"stopped_at"`
				TagIDs      []string `json:"tag_ids"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				http.Error(w, "bad json", http.StatusBadRequest)
				return
			}
			mu.Lock()
			found := false
			for _, e := range entries {
				if e.ExternalID != externalID {
					continue
				}
				found = true
				e.Description = body.Description
				e.StartedAt = body.StartedAt
				e.StoppedAt = body.StoppedAt
				e.Tags = nil
				for _, id := range body.TagIDs {
					for _, tag := range tags {
						if tag.ExternalID == id {
							e.Tags = append(e.Tags, tag)
						}
					}
				}
				puts++
			}
			mu.Unlock()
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
	_ = entries
	return srv, nil, &imports, &puts
}

func TestRegisterActivityMomentCoalescesShortSlices(t *testing.T) {
	srv, _, imports, puts := newFakeActivityServer(t)
	c := NewClient(Config{BaseURL: srv.URL + "/api/v1", Token: "test", VectorName: "Focus Helper", TagName: "Hiperfoco"})
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	m1 := Moment{
		Subject: "Claude: project", Level: "activity",
		StartedAt: start, EndedAt: start.Add(30 * time.Second),
		Tags: []string{"Hiperfoco"}, Description: FormatTrackingDescription("Claude: project"),
	}
	if err := c.RegisterActivityMoment(context.Background(), m1); err != nil {
		t.Fatal(err)
	}
	if *imports != 1 || *puts != 0 {
		t.Fatalf("after first span: imports=%d puts=%d", *imports, *puts)
	}

	// Same subject 30s later (micro-fragment): update the existing entry.
	m2 := Moment{
		Subject: "Claude: project", Level: "activity",
		StartedAt: start.Add(time.Minute), EndedAt: start.Add(90 * time.Second),
		Tags: []string{"Working"}, Description: FormatTrackingDescription("Claude: project"),
	}
	if err := c.RegisterActivityMoment(context.Background(), m2); err != nil {
		t.Fatal(err)
	}
	if *imports != 1 || *puts != 1 {
		t.Fatalf("after merge: imports=%d puts=%d, want 1 and 1", *imports, *puts)
	}

	// A different subject is a separate entry.
	m3 := Moment{
		Subject: "OpenCode: other", Level: "activity",
		StartedAt: start.Add(100 * time.Second), EndedAt: start.Add(130 * time.Second),
		Tags: []string{"Hiperfoco"}, Description: FormatTrackingDescription("OpenCode: other"),
	}
	if err := c.RegisterActivityMoment(context.Background(), m3); err != nil {
		t.Fatal(err)
	}
	if *imports != 2 {
		t.Fatalf("after subject switch: imports=%d, want 2", *imports)
	}

	// Same subject after a long gap is not merged.
	m4 := Moment{
		Subject: "OpenCode: other", Level: "activity",
		StartedAt: start.Add(10 * time.Minute), EndedAt: start.Add(10*time.Minute + 30*time.Second),
		Tags: []string{"Hiperfoco"}, Description: FormatTrackingDescription("OpenCode: other"),
	}
	if err := c.RegisterActivityMoment(context.Background(), m4); err != nil {
		t.Fatal(err)
	}
	if *imports != 3 {
		t.Fatalf("after long gap: imports=%d, want 3", *imports)
	}

	// A fresh client (daemon restart) loads the latest entry from OpenTogg and
	// still merges the next adjacent slice into it.
	c2 := NewClient(Config{BaseURL: srv.URL + "/api/v1", Token: "test", VectorName: "Focus Helper", TagName: "Hiperfoco"})
	m5 := Moment{
		Subject: "OpenCode: other", Level: "activity",
		StartedAt: start.Add(10*time.Minute + time.Minute), EndedAt: start.Add(10*time.Minute + 90*time.Second),
		Tags: []string{"Hiperfoco"}, Description: FormatTrackingDescription("OpenCode: other"),
	}
	if err := c2.RegisterActivityMoment(context.Background(), m5); err != nil {
		t.Fatal(err)
	}
	if *imports != 3 || *puts != 2 {
		t.Fatalf("after restart merge: imports=%d puts=%d, want 3 and 2", *imports, *puts)
	}
	// An out-of-order older slice already covered by the merged entry is ignored.
	stale := Moment{
		Subject: "OpenCode: other", Level: "activity",
		StartedAt: start.Add(10*time.Minute + 20*time.Second), EndedAt: start.Add(10*time.Minute + 50*time.Second),
		Tags: []string{"Hiperfoco"}, Description: FormatTrackingDescription("OpenCode: other"),
	}
	if err := c2.RegisterActivityMoment(context.Background(), stale); err != nil {
		t.Fatal(err)
	}
	if *imports != 3 || *puts != 2 {
		t.Fatalf("stale slice changed entries: imports=%d puts=%d", *imports, *puts)
	}

	// Verify the merged entry has the combined window and tags.
	entries, err := c.ListTimeEntries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var merged *TimeEntry
	for i := range entries {
		if entries[i].ExternalID == "ext-1" {
			merged = &entries[i]
		}
	}
	if merged == nil {
		t.Fatal("merged entry ext-1 not found")
	}
	if merged.StartedAt != start || merged.StoppedAt == nil || !merged.StoppedAt.Equal(start.Add(90*time.Second)) {
		t.Fatalf("merged window = %v .. %v", merged.StartedAt, merged.StoppedAt)
	}
	if merged.Description != "Tracking: Claude: project" {
		t.Fatalf("merged description = %q, want a stable description with no duration/tags embedded", merged.Description)
	}
	tagNames := make([]string, len(merged.Tags))
	for i, tag := range merged.Tags {
		tagNames[i] = tag.Name
	}
	if !strings.Contains(strings.Join(tagNames, ","), "Hiperfoco") || !strings.Contains(strings.Join(tagNames, ","), "Working") {
		t.Fatalf("merged tags = %v, want Hiperfoco and Working", tagNames)
	}
}

// TestRegisterActivityMomentContinuingSessionNeverReimports reproduces the
// reported bug where one 7-minute session produced 9 separate OpenTogg rows
// (one new import every ~30s tick) instead of extending a single entry.
func TestRegisterActivityMomentContinuingSessionNeverReimports(t *testing.T) {
	srv, _, imports, puts := newFakeActivityServer(t)
	c := NewClient(Config{BaseURL: srv.URL + "/api/v1", Token: "test", VectorName: "Focus Helper", TagName: "Hiperfoco"})
	start := time.Date(2026, 12, 16, 3, 44, 0, 0, time.UTC)
	id := ActivityID(start, "Claude: api-dashboard")

	for i := 1; i <= 9; i++ {
		m := Moment{
			ID:        id,
			Subject:   "Claude: api-dashboard",
			Level:     "activity",
			StartedAt: start,
			EndedAt:   start.Add(time.Duration(i) * 30 * time.Second),
			Tags:      []string{"Hiperfoco"},
		}
		if err := c.RegisterActivityMoment(context.Background(), m); err != nil {
			t.Fatalf("tick %d: %v", i, err)
		}
	}
	if *imports != 1 || *puts != 8 {
		t.Fatalf("imports=%d puts=%d, want 1 import and 8 PATCHes for one continuing session", *imports, *puts)
	}

	entries, err := c.ListTimeEntries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("entries = %d, want exactly 1 row for the whole session", len(entries))
	}
	if want := start.Add(9 * 30 * time.Second); !entries[0].StoppedAt.Equal(want) {
		t.Fatalf("stopped_at = %v, want %v", entries[0].StoppedAt, want)
	}
}

func TestAccumulatedFocusDurationResumesRecentSession(t *testing.T) {
	base := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	stop := func(t time.Time) *time.Time { return &t }
	mk := func(desc string, start, end time.Time) TimeEntry {
		return TimeEntry{Description: desc, StartedAt: start, StoppedAt: stop(end)}
	}
	entries := []TimeEntry{
		mk("Tracking: Claude: old · 20m0s", base.Add(-90*time.Minute), base.Add(-70*time.Minute)),
		mk("Tracking: Claude: project · 10m0s", base, base.Add(10*time.Minute)),
		mk("Hyperfocus (warning) · Claude: project · 10m0s", base, base.Add(10*time.Minute)),
		mk("Tracking: OpenCode: other · 1m0s", base.Add(11*time.Minute), base.Add(12*time.Minute)),
		mk("Tracking: Claude: project · 3m0s", base.Add(12*time.Minute+30*time.Second), base.Add(15*time.Minute+30*time.Second)),
		mk("Body & sensory check: water", base.Add(16*time.Minute), base.Add(17*time.Minute)),
	}
	now := base.Add(20 * time.Minute)
	if got, want := AccumulatedFocusDuration(entries, now, 10*time.Minute), 14*time.Minute; got != want {
		t.Fatalf("accumulated focus = %v, want %v", got, want)
	}
	if got := AccumulatedFocusDuration(entries, base.Add(30*time.Minute), 10*time.Minute); got != 0 {
		t.Fatalf("stale session focus = %v, want 0", got)
	}
	// Overlapping duplicates are counted once.
	overlap := []TimeEntry{
		mk("Tracking: Claude: a · 10m0s", base, base.Add(10*time.Minute)),
		mk("Tracking: Claude: a · 5m0s", base.Add(5*time.Minute), base.Add(15*time.Minute)),
	}
	if got, want := AccumulatedFocusDuration(overlap, base.Add(16*time.Minute), 5*time.Minute), 15*time.Minute; got != want {
		t.Fatalf("overlap focus = %v, want %v", got, want)
	}
}
