package panel

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/state"
)

func TestSensoryCheckRegistersRelaxEntry(t *testing.T) {
	var importBody map[string]any
	ot := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == "GET" && r.URL.Path == "/api/v1/tags":
			_, _ = w.Write([]byte(`{"data":[{"external_id":"relax-uuid","name":"Relax"}]}`))
		case r.Method == "GET" && r.URL.Path == "/api/v1/vectors":
			_, _ = w.Write([]byte(`{"data":[{"external_id":"vector-uuid","name":"Focus Helper","color":"#6B7280"}]}`))
		case r.Method == "POST" && r.URL.Path == "/api/v1/import":
			_ = json.NewDecoder(r.Body).Decode(&importBody)
			_, _ = w.Write([]byte(`{"message":"ok"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer ot.Close()

	client := opentogg.NewClient(opentogg.Config{BaseURL: ot.URL + "/api/v1", Token: "test", VectorName: "Focus Helper", TagName: "Hiperfoco"})
	app := state.NewAppState(state.AppStateDependencies{})
	h := NewHandlerWithClient(app, client)

	req := httptest.NewRequest(http.MethodPost, "/api/sensory", strings.NewReader(`{"item":"Drink water"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
	}
	raw, _ := json.Marshal(importBody)
	body := string(raw)
	for _, want := range []string{"Body ", "sensory check: Drink water", `"name":"Relax"`, `"tag_external_ids":["relax-uuid"]`} {
		if !strings.Contains(body, want) {
			t.Errorf("import payload missing %q: %s", want, body)
		}
	}
}
