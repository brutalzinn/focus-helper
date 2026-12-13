package actions

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"focus-helper/src/pkg/models"
)

// A failed action (e.g. webhook server down) must not silence the rest of the alert.
func TestSequenceContinuesAfterFailedAction(t *testing.T) {
	st := newTestState(t)
	st.Hyperfocus = &models.HyperfocusState{}
	Init(st)
	var hits int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
	}))
	defer srv.Close()
	dead := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	deadURL := dead.URL
	dead.Close()

	ExecuteSequence([]models.ActionConfig{
		{Type: models.ActionWebHook, URL: deadURL},
		{Type: models.ActionWebHook, URL: srv.URL},
	})
	if atomic.LoadInt32(&hits) != 1 {
		t.Fatal("second action did not run after the first failed")
	}
}
