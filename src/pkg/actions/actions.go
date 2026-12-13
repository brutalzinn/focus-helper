package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"focus-helper/src/pkg/audio"
	"focus-helper/src/pkg/config"
	"focus-helper/src/pkg/integrations"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/persona"
	"focus-helper/src/pkg/state"
	"focus-helper/src/pkg/youtube"
)

var (
	mu               sync.Mutex // guards the cancel funcs
	execMu           sync.Mutex // one action plays at a time
	currentAppState  *state.AppState
	actionCancelFn   context.CancelFunc
	sequenceCancelFn context.CancelFunc
)

// Alert sequences wait their turn in a FIFO queue and run one at a time,
// so an alert fired while another is playing is delayed, not lost.
const queueSize = 32

type job struct {
	actions []models.ActionConfig
	done    chan struct{}
}

var (
	queue     = make(chan job, queueSize)
	startOnce sync.Once
)

func Init(appState *state.AppState) {
	currentAppState = appState
}

func Execute(action models.ActionConfig) error {
	execMu.Lock()
	defer execMu.Unlock()
	currentAppState.EventChannel <- state.AppEvent{Type: "STOP_LISTENING"}
	ctx, cancel := context.WithCancel(context.Background())
	mu.Lock()
	actionCancelFn = cancel
	mu.Unlock()
	defer func() {
		cancel()
		fmt.Println("[Executor] Sending START_LISTENING event.")
		currentAppState.EventChannel <- state.AppEvent{Type: "START_LISTENING"}
	}()
	log.Printf("EXECUTING ACTION: Type=%s", action.Type)
	switch action.Type {
	case models.ActionSound:
		return executeSound(ctx, action)
	case models.ActionStop:
		return StopCurrentActions()
	case models.ActionSpeak:
		return executeSpeakAction(ctx, action)
	case models.ActionYoutubeAudio:
		return executeYouTubeAudio(ctx, action)
	case models.ActionWebHook:
		return executeWebHook(ctx, action)
	case models.ActionPopup:
		err := currentAppState.Notifier.Popup(action.PopupTitle, action.PopupMessage)
		return err
	default:
		return fmt.Errorf("wrong action: %s", action.Type)
	}
}

func executeSound(ctx context.Context, action models.ActionConfig) error {
	done := make(chan error)
	go func() {
		if action.Volume == 0 {
			action.Volume = 1.0
		}
		done <- audio.PlaySound(config.GetAssetPath(action.SoundFile), action.Volume)
	}()
	select {
	case <-ctx.Done():
		log.Println("Sound action cancelled.")
		audio.StopCurrentSound()
		return fmt.Errorf("action cancelled")
	case err := <-done:
		return err
	}
}

func executeSpeakAction(ctx context.Context, action models.ActionConfig) error {
	done := make(chan error)
	go func() {
		currentPersona, err := persona.GetPersona(currentAppState.AppConfig.PersonaName, currentAppState.VarProcessor)
		if err != nil {
			log.Printf("error on get person: %v", err)
			done <- err
			return
		}
		finalText, err := currentPersona.GetText(currentAppState.Language, action.Text)
		if err != nil {
			done <- err
			return
		}
		done <- currentPersona.ProcessAudio(finalText)
	}()
	select {
	case <-ctx.Done():
		log.Println("Sound action cancelled.")
		audio.StopCurrentSound()
		return fmt.Errorf("action cancelled")
	case err := <-done:
		return err
	}
}

// executeYouTubeAudio gets the clip from the goyoutube plugin and plays it.
func executeYouTubeAudio(ctx context.Context, action models.ActionConfig) error {
	done := make(chan error, 1)
	go func() {
		dir := filepath.Join(config.GetUserConfigPath(), config.TEMP_AUDIO_DIR)
		if err := os.MkdirAll(dir, 0o755); err != nil {
			done <- err
			return
		}
		path := filepath.Join(dir, fmt.Sprintf("%d_youtube.mp3", time.Now().UnixNano()))
		defer os.Remove(path)
		if err := youtube.FetchToFile(ctx, strings.TrimSpace(action.URL), action.StartAt, action.EndAt, path); err != nil {
			done <- err
			return
		}
		vol := action.Volume
		if vol == 0 {
			vol = 1.0
		}
		done <- audio.PlaySound(path, vol)
	}()
	select {
	case <-ctx.Done():
		audio.StopCurrentSound()
		return fmt.Errorf("action cancelled")
	case err := <-done:
		return err
	}
}

func executeWebHook(ctx context.Context, action models.ActionConfig) error {
	body := map[string]any{
		"title": "Hyperfocus Level",
		"level": currentAppState.Hyperfocus.Level,
	}
	json, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("failed to marshal body: %w", err)
	}
	return integrations.TriggerWebhook(action.URL, json)
}

func StopCurrentActions() error {
	mu.Lock()
	defer mu.Unlock()
	log.Println("Stopping all running actions...")
	if actionCancelFn != nil {
		actionCancelFn()
		actionCancelFn = nil
	}
	if sequenceCancelFn != nil {
		sequenceCancelFn()
		sequenceCancelFn = nil
	}
	// drop alerts still waiting in the queue
drain:
	for {
		select {
		case j := <-queue:
			close(j.done)
		default:
			break drain
		}
	}
	audio.StopCurrentSound()
	return nil
}

// ExecuteSequence queues an alert sequence and returns when it has played
// (or was dropped by a STOP). Sequences run one after another.
func ExecuteSequence(actions []models.ActionConfig) {
	startOnce.Do(func() { go worker() })
	j := job{actions: actions, done: make(chan struct{})}
	mu.Lock()
	busy := sequenceCancelFn != nil
	mu.Unlock()
	select {
	case queue <- j:
		if busy {
			log.Printf("Alert waiting for its turn (%d in line)", len(queue))
		}
	default:
		log.Printf("Alert queue full (%d), dropping sequence", queueSize)
		return
	}
	<-j.done
}

func worker() {
	for j := range queue {
		runSequence(j.actions)
		close(j.done)
	}
}

func runSequence(actions []models.ActionConfig) {
	ctx, cancel := context.WithCancel(context.Background())
	mu.Lock()
	sequenceCancelFn = cancel
	mu.Unlock()
	defer func() {
		mu.Lock()
		sequenceCancelFn = nil
		mu.Unlock()
		log.Println("--- Action Sequence Finished ---")
	}()
	log.Println("--- Starting Action Sequence ---")
	for i, action := range actions {
		select {
		case <-ctx.Done():
			log.Println("Action sequence cancelled.")
			return
		default:
		}
		log.Printf("Executing action %d/%d of sequence...", i+1, len(actions))
		if err := Execute(action); err != nil {
			log.Printf("Stopping sequence due to action error: %v", err)
			return
		}
	}
}
