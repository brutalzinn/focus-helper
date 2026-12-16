package actions

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/speech"
)

// A failed action (e.g. webhook server down) must not silence the rest of the alert.
func TestSpeakActionSplitsWarningIntoVoicePhrases(t *testing.T) {
	origSay := speakPhrase
	defer func() { speakPhrase = origSay }()
	var spoken []string
	speakPhrase = func(text string, opts speech.Options) error {
		spoken = append(spoken, text)
		return nil
	}
	origState := currentAppState
	currentAppState = nil
	defer func() { currentAppState = origState }()

	err := executeSpeakAction(context.Background(), models.ActionConfig{
		Type: models.ActionSpeak,
		Text: "Warning. Focus time five minutes. Stop at the next safe point.",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Warning.", "Focus time five minutes.", "Stop at the next safe point."}
	if len(spoken) != len(want) {
		t.Fatalf("spoken = %#v, want %#v", spoken, want)
	}
	for i := range want {
		if spoken[i] != want[i] {
			t.Errorf("spoken[%d] = %q, want %q", i, spoken[i], want[i])
		}
	}
}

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
