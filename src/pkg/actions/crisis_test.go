package actions

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"focus-helper/src/pkg/models"
)

func TestCrisisModeMutesSoundAndSpeakButNotWebhook(t *testing.T) {
	st := webhookState(t)
	Init(st)
	t.Cleanup(func() { SetCrisisModeFn(nil) })
	SetCrisisModeFn(func() bool { return true })

	// Speak would otherwise block on real TTS; muting must short-circuit
	// before any speech/audio work happens.
	if err := executeAction(models.ActionConfig{Type: models.ActionSpeak}); err != nil {
		t.Errorf("muted SPEAK_VOICE should return nil, got %v", err)
	}
	if err := executeAction(models.ActionConfig{Type: models.ActionSound}); err != nil {
		t.Errorf("muted SOUND should return nil, got %v", err)
	}
	if err := executeAction(models.ActionConfig{Type: models.ActionYoutubeAudio}); err != nil {
		t.Errorf("muted YOUTUBE_AUDIO should return nil, got %v", err)
	}

	hit := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hit <- struct{}{}
	}))
	defer srv.Close()

	ExecuteSequence([]models.ActionConfig{{Type: models.ActionWebHook, URL: srv.URL}})
	select {
	case <-hit:
	case <-time.After(1 * time.Second):
		t.Fatal("webhook actions must keep running in crisis mode")
	}
}

func TestNotCrisisModeRunsNormally(t *testing.T) {
	SetCrisisModeFn(func() bool { return false })
	t.Cleanup(func() { SetCrisisModeFn(nil) })
	if mutedByCrisisMode(models.ActionSound) {
		t.Error("expected ActionSound to run when not in crisis mode")
	}
}
