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
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
	"focus-helper/src/pkg/youtube"
)

var (
	mu               sync.Mutex // guards the cancel funcs
	execMu           sync.Mutex // one action plays at a time
	currentAppState  *state.AppState
	actionCancelFn   context.CancelFunc
	sequenceCancelFn context.CancelFunc
	speakPhrase      = speech.SayOptions // test seam for split TTS playback

	// isCrisisMode is a test/wiring seam: main.go points it at
	// capacitySvc.GetStatus().Mode == capacity.ModeCrisis. Left nil (or
	// returning false) outside crisis mode, in which actions run normally.
	isCrisisMode func() bool
)

// SetCrisisModeFn wires the capacity service's crisis check into the action
// executor, so audible actions (SOUND, SPEAK_VOICE, YOUTUBE_AUDIO) are muted
// while telemetry/webhook actions keep running.
func SetCrisisModeFn(fn func() bool) {
	isCrisisMode = fn
}

func mutedByCrisisMode(actionType models.ActionType) bool {
	if isCrisisMode == nil {
		return false
	}
	return isAudibleOutputAction(actionType) && isCrisisMode()
}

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

// Execute runs one action as a standalone sequence. It gates activity
// listening around the action so alert audio is never counted as input.
func Execute(action models.ActionConfig) error {
	gate := actionProducesAudio(action)
	if gate {
		setListening(false)
		defer setListening(true)
		audio.BeginDucking()
		defer audio.EndDucking()
	}
	return executeAction(action)
}

func executeAction(action models.ActionConfig) error {
	execMu.Lock()
	defer execMu.Unlock()
	ctx, cancel := context.WithCancel(context.Background())
	mu.Lock()
	actionCancelFn = cancel
	mu.Unlock()
	defer func() {
		cancel()
		mu.Lock()
		actionCancelFn = nil
		mu.Unlock()
	}()
	log.Printf("EXECUTING ACTION: Type=%s", action.Type)
	if mutedByCrisisMode(action.Type) {
		log.Printf("ACTION MUTED: Type=%s (crisis mode)", action.Type)
		return nil
	}
	switch action.Type {
	case models.ActionSound:
		return executeSound(ctx, action)
	case models.ActionStop:
		return StopCurrentActions()
	case models.ActionSpeak:
		return executeSpeakAction(ctx, action)
	case models.ActionYoutubeAudio:
		return executeYouTubeAudio(ctx, action)
	case models.ActionWebHook, models.ActionRChatWebhook:
		return executeWebHook(ctx, action)
	case models.ActionRChatWakeup:
		return executeRChatWakeup(action)
	case models.ActionMagiDecision:
		return executeMagiDecision(ctx, action)
	default:
		return fmt.Errorf("wrong action: %s", action.Type)
	}
}

func executeSound(ctx context.Context, action models.ActionConfig) error {
	done := make(chan error)
	go func() {
		volume := action.Volume
		if volume == 0 {
			volume = 1.0
		}
		done <- audio.PlaySound(config.GetAssetPath(action.SoundFile), volume)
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
	text := action.Text
	if currentAppState != nil && currentAppState.VarProcessor != nil {
		text = currentAppState.VarProcessor.Process(text, "")
	}
	opts := speechOptions(action)
	var firstErr error
	for _, phrase := range speech.SplitText(text) {
		if ctx.Err() != nil {
			log.Println("Speech action cancelled.")
			audio.StopCurrentSound()
			return fmt.Errorf("action cancelled")
		}
		done := make(chan error, 1)
		go func(phrase string) {
			done <- speakPhrase(phrase, opts)
		}(phrase)
		select {
		case <-ctx.Done():
			log.Println("Speech action cancelled.")
			audio.StopCurrentSound()
			return fmt.Errorf("action cancelled")
		case err := <-done:
			if err != nil {
				log.Printf("Speech phrase failed, continuing: %v", err)
				if firstErr == nil {
					firstErr = err
				}
			}
		}
	}
	return firstErr
}

func speechOptions(action models.ActionConfig) speech.Options {
	opts := speech.Options{}
	if currentAppState != nil && currentAppState.AppConfig != nil {
		cfg := currentAppState.AppConfig.Speech
		opts.Engine = cfg.Engine
		opts.Voice = cfg.Voice
		opts.Rate = cfg.Rate
		opts.Volume = cfg.Volume
	}
	if action.Voice != "" {
		opts.Voice = action.Voice
	}
	if action.Rate > 0 {
		opts.Rate = action.Rate
	}
	if action.Volume > 0 {
		opts.Volume = action.Volume
	}
	return opts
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
		volume := action.Volume
		if volume == 0 {
			volume = 1.0
		}
		done <- audio.PlaySound(path, volume)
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
	if !action.IsEnabled() {
		log.Printf("Webhook action disabled, skipping.")
		return nil
	}
	if strings.TrimSpace(action.URL) == "" {
		log.Printf("Webhook URL not set, skipping.")
		return nil
	}

	payload, err := webhookPayload(action)
	if err != nil {
		return err
	}

	headers := make(map[string]string, len(action.Headers))
	for key, value := range action.Headers {
		headers[key] = processText(value)
	}

	timeout := action.Timeout.Duration
	if timeout <= 0 {
		timeout = integrations.DefaultWebhookTimeout
	}
	backoff := action.RetryBackoff.Duration
	if backoff <= 0 {
		backoff = integrations.DefaultRetryBackoff
	}

	err = integrations.Send(ctx, integrations.WebhookRequest{
		URL:          processText(action.URL),
		Headers:      headers,
		Payload:      payload,
		Timeout:      timeout,
		Retries:      action.Retries,
		RetryBackoff: backoff,
	})
	if err != nil {
		log.Printf("Webhook action failed: %v", err)
	}
	return err
}

func webhookPayload(action models.ActionConfig) ([]byte, error) {
	now := time.Now()
	level := ""
	if currentAppState != nil && currentAppState.Hyperfocus != nil {
		level = currentAppState.Hyperfocus.Level
	}

	profile := ""
	subject := ""
	username := ""
	duration := time.Duration(0)
	if currentAppState != nil {
		if currentAppState.AppConfig != nil {
			profile = currentAppState.AppConfig.ProfileName
			username = currentAppState.AppConfig.Username
		}
		subject = currentAppState.Subject()
		duration = currentAppState.UsageDurationAt(now)
	}
	if subject == "" {
		subject = "General Use"
	}

	body := map[string]any{
		"source":           "focus-helper",
		"event":            "hyperfocus",
		"level":            level,
		"duration":         duration.Round(time.Second).String(),
		"duration_seconds": int64(duration.Seconds()),
		"subject":          subject,
		"profile":          profile,
		"username":         username,
		"timestamp":        now.Format(time.RFC3339),
	}
	for key, value := range action.Body {
		body[key] = processText(value)
	}

	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("failed to marshal webhook body: %w", err)
	}
	return payload, nil
}

func processText(text string) string {
	if currentAppState != nil && currentAppState.VarProcessor != nil {
		return currentAppState.VarProcessor.Process(text, "")
	}
	return text
}

// isAudibleOutputAction is the action types that directly produce sound.
// MAGI_DECIDE is a decision step, not audible output itself, but its
// fallback may end up speaking, so actionProducesAudio (used to gate activity
// listening) includes it separately rather than muting the decision itself.
func isAudibleOutputAction(actionType models.ActionType) bool {
	switch actionType {
	case models.ActionSound, models.ActionSpeak, models.ActionYoutubeAudio:
		return true
	default:
		return false
	}
}

func actionProducesAudio(action models.ActionConfig) bool {
	return isAudibleOutputAction(action.Type) || action.Type == models.ActionMagiDecision
}

func sequenceProducesAudio(actions []models.ActionConfig) bool {
	for _, action := range actions {
		if action.IsEnabled() && actionProducesAudio(action) {
			return true
		}
	}
	return false
}

func setListening(listening bool) {
	if currentAppState == nil {
		return
	}
	event := "STOP_LISTENING"
	if listening {
		event = "START_LISTENING"
	}
	log.Printf("[Executor] Sending %s event.", event)
	currentAppState.SetListening(listening)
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
	if currentAppState != nil && currentAppState.SensoryPauseActive() {
		log.Println("Body & sensory check active, skipping alert sequence.")
		return
	}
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

	// Gate listening and duck other audio for the whole action array, not
	// between actions, so every clip shares one ducking session and volume is
	// restored only after the whole array finishes.
	gate := sequenceProducesAudio(actions)
	if gate {
		setListening(false)
		defer setListening(true)
		audio.BeginDucking()
		defer audio.EndDucking()
	}

	log.Println("--- Starting Action Sequence ---")
	for i, action := range actions {
		select {
		case <-ctx.Done():
			log.Println("Action sequence cancelled.")
			return
		default:
		}
		if currentAppState != nil && currentAppState.SensoryPauseActive() {
			log.Println("Body & sensory check active, stopping alert sequence.")
			return
		}
		if !action.IsEnabled() {
			log.Printf("Action %d/%d disabled, skipping", i+1, len(actions))
			continue
		}
		log.Printf("Executing action %d/%d of sequence...", i+1, len(actions))
		if err := executeAction(action); err != nil {
			// keep going: one failed action (webhook down, missing sound) must not silence the alert
			log.Printf("Action %d/%d failed, continuing: %v", i+1, len(actions), err)
		}
	}
}
