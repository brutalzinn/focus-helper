package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/state"

	"golang.org/x/net/websocket"
)

func TestWebSocketPushesStatus(t *testing.T) {
	app := state.NewAppState(state.AppStateDependencies{})
	srv := httptest.NewServer(NewHandlerWithClient(app, nil))
	defer srv.Close()

	wsURL := "ws" + strings.TrimPrefix(srv.URL, "http") + "/ws"
	ws, err := websocket.Dial(wsURL, "", "http://localhost/")
	if err != nil {
		t.Fatalf("websocket dial: %v", err)
	}
	defer ws.Close()
	_ = ws.SetDeadline(time.Now().Add(2 * time.Second))

	gotStatus := false
	for i := 0; i < 4; i++ {
		var msg map[string]any
		if err := websocket.JSON.Receive(ws, &msg); err != nil {
			t.Fatalf("receive: %v", err)
		}
		if msg["type"] == "status" {
			if _, ok := msg["status"].(map[string]any); !ok {
				t.Fatalf("status message missing status payload: %v", msg)
			}
			gotStatus = true
			break
		}
	}
	if !gotStatus {
		t.Fatal("did not receive status update over websocket")
	}
}

type fakeTimerEntry struct {
	ID          int64            `json:"id"`
	ExternalID  string           `json:"external_id"`
	Description string           `json:"description"`
	StartedAt   string           `json:"started_at"`
	StoppedAt   *string          `json:"stopped_at"`
	Vector      *opentogg.Vector `json:"vector"`
	Tags        []opentogg.Tag   `json:"tags"`
}

func TestSensoryCheckTogglesOpenToggTimer(t *testing.T) {
	var mu sync.Mutex
	nextID := int64(0)
	var running *fakeTimerEntry
	starts, stops, puts := 0, 0, 0
	var lastStart map[string]any
	var lastPut map[string]any
	vector := opentogg.Vector{ExternalID: "vector-uuid", Name: "Focus Helper", Color: "#6B7280"}
	relax := opentogg.Tag{ExternalID: "relax-uuid", Name: "Relax"}

	ot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/tags":
			_, _ = w.Write([]byte(`{"data":[{"external_id":"relax-uuid","name":"Relax"}]}`))
		case r.Method == "GET" && r.URL.Path == "/api/v1/vectors":
			_, _ = w.Write([]byte(`{"data":[{"external_id":"vector-uuid","name":"Focus Helper","color":"#6B7280"}]}`))
		case r.Method == "GET" && r.URL.Path == "/api/v1/time-entries/current":
			mu.Lock()
			cur := running
			mu.Unlock()
			if cur == nil {
				_, _ = w.Write([]byte(`{"running":false,"data":null}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"running": true, "data": cur})
		case r.Method == "POST" && r.URL.Path == "/api/v1/time-entries":
			_ = json.NewDecoder(r.Body).Decode(&lastStart)
			mu.Lock()
			starts++
			nextID++
			entry := &fakeTimerEntry{
				ID:          nextID,
				ExternalID:  "timer-" + string(rune('0'+nextID)),
				Description: lastStart["description"].(string),
				StartedAt:   "2026-12-21T10:00:00Z",
				Vector:      &vector,
			}
			running = entry
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": entry})
		case r.Method == "PUT" && strings.HasPrefix(r.URL.Path, "/api/v1/time-entries/"):
			_ = json.NewDecoder(r.Body).Decode(&lastPut)
			mu.Lock()
			puts++
			if running != nil {
				if desc, ok := lastPut["description"].(string); ok {
					running.Description = desc
				}
				if ids, ok := lastPut["tag_ids"].([]any); ok && len(ids) == 1 && ids[0] == "relax-uuid" {
					running.Tags = []opentogg.Tag{relax}
				}
			}
			entry := running
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": entry})
		case r.Method == "PATCH" && r.URL.Path == "/api/v1/time-entries/current/stop":
			mu.Lock()
			if running == nil {
				mu.Unlock()
				http.Error(w, `{"message":"No running timer."}`, http.StatusNotFound)
				return
			}
			stops++
			stopped := "2026-12-21T10:05:00Z"
			running.StoppedAt = &stopped
			entry := running
			running = nil
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"data": entry})
		default:
			http.NotFound(w, r)
		}
	}))
	defer ot.Close()

	client := opentogg.NewClient(opentogg.Config{BaseURL: ot.URL + "/api/v1", Token: "test", VectorName: "Focus Helper", TagName: "Hiperfoco"})
	app := state.NewAppState(state.AppStateDependencies{})
	h := NewHandlerWithClient(app, client)

	// Checking an item starts a running OpenTogg timer with the Relax tag.
	req := httptest.NewRequest(http.MethodPost, "/api/sensory", strings.NewReader(`{"item":"Drink water"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("start status = %d body=%s", rec.Code, rec.Body.String())
	}
	raw, _ := json.Marshal(lastStart)
	body := string(raw)
	if lastStart["description"] != "Body & sensory check: Drink water" || lastStart["vector_id"] != "vector-uuid" {
		t.Errorf("start payload = %s", body)
	}
	if starts != 1 || puts != 1 || stops != 0 {
		t.Fatalf("after start: starts=%d puts=%d stops=%d", starts, puts, stops)
	}
	if !strings.Contains(rec.Body.String(), `"running":true`) {
		t.Fatalf("start response = %s", rec.Body.String())
	}
	if _, ok := lastPut["stopped_at"]; ok {
		t.Fatalf("tag update must not stop running timer: %v", lastPut)
	}
	if !app.SensoryPauseActive() {
		t.Fatal("sensory pause not active after starting timer")
	}

	// GET reports the active sensory timer.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/sensory", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"running":true`) || !strings.Contains(rec.Body.String(), `"item":"Drink water"`) {
		t.Fatalf("GET status = %d body=%s", rec.Code, rec.Body.String())
	}

	// Unchecking the same item stops and pushes the finished entry.
	req = httptest.NewRequest(http.MethodPost, "/api/sensory", strings.NewReader(`{"item":"Drink water"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("stop status = %d body=%s", rec.Code, rec.Body.String())
	}
	if starts != 1 || stops != 1 {
		t.Fatalf("after stop: starts=%d stops=%d", starts, stops)
	}
	if !strings.Contains(rec.Body.String(), `"running":false`) {
		t.Fatalf("stop response = %s", rec.Body.String())
	}
	if app.SensoryPauseActive() {
		t.Fatal("sensory pause still active after stopping timer")
	}

	// Checking another item starts a new timer entry.
	req = httptest.NewRequest(http.MethodPost, "/api/sensory", strings.NewReader(`{"item":"Take one slow breath"}`))
	req.Header.Set("Content-Type", "application/json")
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || starts != 2 {
		t.Fatalf("second start status = %d starts=%d body=%s", rec.Code, starts, rec.Body.String())
	}
	if lastStart["description"] != "Body & sensory check: Take one slow breath" {
		t.Fatalf("second start payload = %v", lastStart)
	}
}
