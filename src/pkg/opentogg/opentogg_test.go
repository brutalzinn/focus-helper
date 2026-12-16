package opentogg

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestEpisodeIDDeterministicUUID(t *testing.T) {
	start := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	a := EpisodeID(start)
	b := EpisodeID(start)
	if a != b {
		t.Fatal("episode id not deterministic")
	}
	if len(a) != 36 || strings.Count(a, "-") != 4 {
		t.Fatalf("episode id = %q, want UUID format", a)
	}
	if a == EpisodeID(start.Add(time.Second)) {
		t.Fatal("different start produced same id")
	}
}

func TestLoadConfigFromEnvFile(t *testing.T) {
	dir := t.TempDir()
	env := filepath.Join(dir, "opentogg.env")
	content := "NAME='opentogg'\nBASE_URL='https://opentogg.example/api/v1'\nTOKEN='secret-token'\n"
	if err := os.WriteFile(env, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FOCUSHELPER_OPENTOGG_ENV", env)
	t.Setenv("FOCUSHELPER_OPENTOGG_URL", "")
	t.Setenv("FOCUSHELPER_OPENTOGG_TOKEN", "")
	t.Setenv("OPENTOGG_BASE_URL", "")
	t.Setenv("OPENTOGG_TOKEN", "")
	t.Setenv("BASE_URL", "")
	t.Setenv("TOKEN", "")
	cfg := LoadConfig()
	if cfg.BaseURL != "https://opentogg.example/api/v1" || cfg.Token != "secret-token" {
		t.Fatalf("config = %+v", cfg)
	}
	if prev := normalizeBaseURL("https://opentogg.example"); prev != "https://opentogg.example/api/v1" {
		t.Fatalf("normalize root = %q", prev)
	}
}

func TestRegisterMomentUsesTagVectorAndImport(t *testing.T) {
	var mu sync.Mutex
	var imports []map[string]any
	tagCreated, vectorCreated := false, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/tags":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == "POST" && r.URL.Path == "/api/v1/tags":
			mu.Lock()
			tagCreated = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"external_id":"tag-uuid","name":"Hiperfoco"}}`))
		case r.Method == "GET" && r.URL.Path == "/api/v1/vectors":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case r.Method == "POST" && r.URL.Path == "/api/v1/vectors":
			mu.Lock()
			vectorCreated = true
			mu.Unlock()
			_, _ = w.Write([]byte(`{"data":{"external_id":"vector-uuid","name":"Focus Helper","color":"#6B7280"}}`))
		case r.Method == "POST" && r.URL.Path == "/api/v1/import":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			imports = append(imports, body)
			mu.Unlock()
			_, _ = w.Write([]byte(`{"message":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL + "/api/v1", Token: "test-token", VectorName: "Focus Helper", TagName: "Hiperfoco"})
	start := time.Date(2026, 12, 16, 18, 0, 0, 0, time.UTC)
	m := Moment{Subject: "Claude: focus-helper", Level: "warning", StartedAt: start, EndedAt: start.Add(45 * time.Minute)}
	if err := c.RegisterMoment(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if !tagCreated || !vectorCreated {
		t.Fatalf("tagCreated=%v vectorCreated=%v", tagCreated, vectorCreated)
	}
	if len(imports) != 1 {
		t.Fatalf("imports = %d", len(imports))
	}
	raw, _ := json.Marshal(imports[0])
	body := string(raw)
	for _, want := range []string{
		`"tag-uuid"`, `"vector-uuid"`, `"Focus Helper"`, `"Hiperfoco"`, `"tag_external_ids":["tag-uuid"]`,
		`"external_id":"` + EpisodeID(start) + `"`, `"started_at":"2026-12-16T18:00:00Z"`,
		`"stopped_at":"2026-12-16T18:45:00Z"`, `Focus (warning)`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("import payload missing %s: %s", want, body)
		}
	}
}

func TestRegisterHyperfocusWindowCreatesOnceThenUpdates(t *testing.T) {
	var (
		imports, puts, lists int
		createdDesc          string
		createdStart         string
		lastPut              map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/tags":
			_, _ = w.Write([]byte(`{"data":[{"external_id":"hiper-id","name":"Hiperfoco"},{"external_id":"working-id","name":"Working"}]}`))
		case r.Method == "GET" && r.URL.Path == "/api/v1/vectors":
			_, _ = w.Write([]byte(`{"data":[{"external_id":"vector-id","name":"Focus Helper","color":"#6B7280"}]}`))
		case r.Method == "POST" && r.URL.Path == "/api/v1/import":
			imports++
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			entries := body["time_entries"].([]any)
			entry := entries[0].(map[string]any)
			createdDesc, _ = entry["description"].(string)
			createdStart, _ = entry["started_at"].(string)
			_, _ = w.Write([]byte(`{"message":"ok"}`))
		case r.Method == "GET" && r.URL.Path == "/api/v1/time-entries":
			lists++
			_, _ = w.Write([]byte(`{"data":[{"id":42,"external_id":"entry-42","description":` + strconvQuote(createdDesc) + `,"started_at":` + strconvQuote(createdStart) + `}]}`))
		case r.Method == "PUT" && r.URL.Path == "/api/v1/time-entries/entry-42":
			puts++
			_ = json.NewDecoder(r.Body).Decode(&lastPut)
			_, _ = w.Write([]byte(`{"data":{"external_id":"entry-42"}}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL + "/api/v1", Token: "test", VectorName: "Focus Helper", TagName: "Hiperfoco"})
	start := time.Date(2026, 12, 16, 10, 0, 0, 0, time.UTC)
	m1 := Moment{StartedAt: start, EndedAt: start.Add(5 * time.Minute), Subject: "Claude: x", Level: "hyperfocus", Tags: []string{"Hiperfoco", "Working"}}
	if err := c.RegisterHyperfocusWindow(context.Background(), "win-1", m1); err != nil {
		t.Fatal(err)
	}
	if imports != 1 || lists != 1 || puts != 0 {
		t.Fatalf("after create: imports=%d lists=%d puts=%d", imports, lists, puts)
	}

	m2 := Moment{StartedAt: start, EndedAt: start.Add(15 * time.Minute), Subject: "Claude: x", Level: "warning", Tags: []string{"Hiperfoco", "Working"}}
	if err := c.RegisterHyperfocusWindow(context.Background(), "win-1", m2); err != nil {
		t.Fatal(err)
	}
	if imports != 1 || puts != 1 {
		t.Fatalf("after update: imports=%d puts=%d, want 1 and 1", imports, puts)
	}
	desc, _ := lastPut["description"].(string)
	if !strings.Contains(desc, "warning") || !strings.Contains(desc, "15m0s") {
		t.Errorf("updated description = %q", desc)
	}
	if stop, _ := lastPut["stopped_at"].(string); stop != "2026-12-16T10:15:00Z" {
		t.Errorf("updated stopped_at = %q", stop)
	}
}

func strconvQuote(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func TestListTimeEntriesPaginates(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer test-token" {
			http.Error(w, "unauthorized", 401)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Query().Get("page") == "1" {
			_, _ = w.Write([]byte(`{"data":[{"id":2,"external_id":"e2","description":"two","started_at":"2026-12-16T10:00:00Z","stopped_at":"2026-12-16T10:30:00Z","vector":{"external_id":"v","name":"Focus Helper"}}],"current_page":1,"last_page":2}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":1,"external_id":"e1","description":"one","started_at":"2026-12-16T09:00:00Z","stopped_at":"2026-12-16T09:15:00Z"}],"current_page":2,"last_page":2}`))
	}))
	defer srv.Close()

	c := NewClient(Config{BaseURL: srv.URL + "/api/v1", Token: "test-token"})
	entries, err := c.ListTimeEntries(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 || entries[0].ID != 2 || entries[1].ID != 1 {
		t.Fatalf("entries = %+v", entries)
	}
}
