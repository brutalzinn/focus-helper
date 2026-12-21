// Package panel serves the focus-helper local web panel. It displays all
// OpenTogg time entries through the OpenTogg API plugin and promotes OpenTogg
// time tracking as the source of truth.
package panel

import (
	"context"
	"embed"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"focus-helper/src/pkg/actions"
	"focus-helper/src/pkg/opentogg"
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

//go:embed index.html
var assets embed.FS

const DefaultAddr = "127.0.0.1:8000"

func Addr() string {
	if addr := strings.TrimSpace(os.Getenv("FOCUSHELPER_PANEL_ADDR")); addr != "" {
		return addr
	}
	return DefaultAddr
}

func Start(ctx context.Context, addr string, appState *state.AppState) error {
	srv := &http.Server{Addr: addr, Handler: NewHandler(appState)}
	go func() {
		<-ctx.Done()
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()
	err := srv.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func NewHandler(appState *state.AppState) http.Handler {
	return NewHandlerWithClient(appState, opentogg.NewClient(opentogg.LoadConfig()))
}

func NewHandlerWithClient(appState *state.AppState, client *opentogg.Client) http.Handler {
	hub := newPanelHub(appState, client)
	mux := http.NewServeMux()
	mux.Handle("/ws", hub.Handler())
	mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/" && r.URL.Path != "/panel" {
			http.NotFound(w, r)
			return
		}
		page, err := assets.ReadFile("index.html")
		if err != nil {
			http.Error(w, "panel UI unavailable", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		_, _ = w.Write(page)
	})
	mux.HandleFunc("/api/status", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, buildStatus(appState))
	})
	mux.HandleFunc("/api/entries", func(w http.ResponseWriter, r *http.Request) {
		if client == nil || !client.Enabled() {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "OpenTogg is not configured"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		entries, err := client.ListTimeEntries(ctx)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"entries":    entries,
			"count":      len(entries),
			"fetched_at": time.Now(),
		})
	})
	mux.HandleFunc("/api/export", func(w http.ResponseWriter, r *http.Request) {
		handleExport(w, r, client)
	})
	mux.HandleFunc("/api/sensory", func(w http.ResponseWriter, r *http.Request) {
		handleSensoryCheck(w, r, client, appState, hub)
	})
	return mux
}

const sensoryDescriptionPrefix = "Body & sensory check: "

func sensoryItem(description string) string {
	if !strings.HasPrefix(description, sensoryDescriptionPrefix) {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(description, sensoryDescriptionPrefix))
}

type sensoryRequest struct {
	Item string `json:"item"`
}

func sensoryPauseStart(at time.Time) time.Time {
	now := time.Now()
	if at.IsZero() || at.After(now) {
		return now
	}
	return at
}

func handleSensoryCheck(w http.ResponseWriter, r *http.Request, client *opentogg.Client, appState *state.AppState, hub *panelHub) {
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "GET or POST required"})
		return
	}
	if client == nil || !client.Enabled() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "OpenTogg is not configured"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	if r.Method == http.MethodGet {
		entry, err := client.CurrentTimer(ctx)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		item := syncSensoryPause(entry, appState)
		var runningEntry *opentogg.TimeEntry
		if item != "" {
			runningEntry = entry
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"running": item != "",
			"item":    item,
			"entry":   runningEntry,
		})
		return
	}
	var req sensoryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid JSON"})
		return
	}
	item := strings.TrimSpace(req.Item)
	if item == "" || len(item) > 120 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "item is required"})
		return
	}
	description := sensoryDescriptionPrefix + item
	current, err := client.CurrentTimer(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if current != nil && current.Description == description {
		if err := client.StopTimer(ctx); err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
			return
		}
		stoppedAt := time.Now()
		if appState != nil {
			appState.StopSensoryPause(stoppedAt)
		}
		if hub != nil {
			hub.bumpVersion()
			hub.broadcast(map[string]any{"type": "sensory", "running": false, "item": item, "stopped_at": stoppedAt})
			hub.broadcastStatus()
			hub.requestEntriesRefresh()
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "running": false, "item": item, "stopped_at": stoppedAt})
		return
	}
	entry, err := client.StartTimer(ctx, description, []string{opentogg.TagRelax})
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	if appState != nil {
		if current == nil || sensoryItem(current.Description) == "" {
			appState.StopSensoryPause(time.Now())
		}
		appState.StartSensoryPause(sensoryPauseStart(entry.StartedAt))
		actions.StopCurrentActions()
	}
	if hub != nil {
		hub.bumpVersion()
		hub.broadcast(map[string]any{"type": "sensory", "running": true, "item": item, "entry": entry})
		hub.broadcastStatus()
		hub.requestEntriesRefresh()
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "running": true, "item": item, "entry": entry})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

type levelStatus struct {
	Index            int    `json:"index"`
	Name             string `json:"name"`
	ThresholdSeconds int64  `json:"threshold_seconds"`
	Reached          bool   `json:"reached"`
	Current          bool   `json:"current"`
}

type statusView struct {
	Now                  time.Time     `json:"now"`
	Profile              string        `json:"profile"`
	Username             string        `json:"username"`
	TimeLocation         string        `json:"time_location"`
	Listening            bool          `json:"listening"`
	Subject              string        `json:"subject"`
	UsageSeconds         int64         `json:"usage_seconds"`
	IdleSeconds          int64         `json:"idle_seconds"`
	CurrentLevel         string        `json:"current_level"`
	CurrentLevelIndex    int           `json:"current_level_index"`
	AlertLevelNames      []string      `json:"alert_level_names"`
	AlertLevels          []levelStatus `json:"alert_levels"`
	NextLevel            string        `json:"next_level"`
	NextLevelSeconds     int64         `json:"next_level_seconds"`
	AtMaximumLevel       bool          `json:"at_maximum_level"`
	Guidance             string        `json:"guidance"`
	HyperfocusMinSeconds int64         `json:"hyperfocus_min_seconds"`
	HyperfocusActive     bool          `json:"hyperfocus_active"`
	HyperfocusLevel      string        `json:"hyperfocus_level"`
	HyperfocusSeconds    int64         `json:"hyperfocus_seconds"`
	HyperfocusStarted    *time.Time    `json:"hyperfocus_started_at,omitempty"`
	SpeechRate           float32       `json:"speech_rate"`
	SpeechVolume         float64       `json:"speech_volume"`
	OpenToggEnabled      bool          `json:"opentogg_enabled"`
}

func buildStatus(appState *state.AppState) statusView {
	now := time.Now()
	v := statusView{
		Now: now, OpenToggEnabled: opentogg.NewClient(opentogg.LoadConfig()).Enabled(),
		CurrentLevel: "normal operation", CurrentLevelIndex: 0,
		Guidance: "No alert active. Keep pacing yourself — you can take a break at any time.",
	}
	if appState == nil {
		return v
	}
	v.Listening = appState.Listening()
	v.Subject = appState.Subject()
	loc := time.Local
	if appState.AppConfig != nil {
		cfg := appState.AppConfig
		v.Profile = cfg.ProfileName
		v.Username = cfg.Username
		v.TimeLocation = cfg.TimeLocation
		v.HyperfocusMinSeconds = int64(cfg.HyperfocusMinDuration.Duration.Seconds())
		v.SpeechRate = cfg.Speech.Rate
		v.SpeechVolume = cfg.Speech.Volume
		if cfg.TimeLocation != "" {
			if loaded, err := time.LoadLocation(cfg.TimeLocation); err == nil {
				loc = loaded
			}
		}
	}
	now = now.In(loc)
	usage := appState.UsageDurationAt(now)
	v.UsageSeconds = int64(usage.Seconds())
	if !appState.LastHumanActivityTime.IsZero() {
		v.IdleSeconds = int64(now.Sub(appState.LastHumanActivityTime).Seconds())
	}
	// Current level: explicit hyperfocus state first, then the configured
	// threshold reached, then any externally triggered current alert index.
	if appState.Hyperfocus != nil {
		v.HyperfocusActive = true
		v.HyperfocusLevel = appState.Hyperfocus.Level
		v.CurrentLevel = appState.Hyperfocus.Level
		t := appState.Hyperfocus.StartTime
		v.HyperfocusStarted = &t
		v.HyperfocusSeconds = int64(now.Sub(t).Seconds())
	} else {
		v.HyperfocusLevel = "normal operation"
	}
	if appState.AppConfig != nil {
		for i, level := range appState.AppConfig.AlertLevels {
			if !level.Enabled {
				continue
			}
			v.AlertLevelNames = append(v.AlertLevelNames, level.Level)
			reached := usage >= level.Threshold.Duration
			v.AlertLevels = append(v.AlertLevels, levelStatus{
				Index:            i + 1,
				Name:             level.Level,
				ThresholdSeconds: int64(level.Threshold.Duration.Seconds()),
				Reached:          reached,
			})
			if level.Level == v.CurrentLevel {
				v.CurrentLevelIndex = i + 1
				v.AlertLevels[len(v.AlertLevels)-1].Current = true
			} else if v.CurrentLevel == "normal operation" && reached {
				v.CurrentLevel = level.Level
				v.CurrentLevelIndex = i + 1
			}
		}
		if cur := appState.CurrentAlertIndex(); cur >= 0 && cur < len(appState.AppConfig.AlertLevels) {
			v.CurrentLevel = appState.AppConfig.AlertLevels[cur].Level
			v.CurrentLevelIndex = cur + 1
		}
		for i := range v.AlertLevels {
			v.AlertLevels[i].Current = v.AlertLevels[i].Index == v.CurrentLevelIndex
		}
		// Next cue and countdown.
		if v.CurrentLevelIndex == 0 && len(v.AlertLevels) > 0 {
			next := v.AlertLevels[0]
			v.NextLevel = next.Name
			remaining := int64(next.ThresholdSeconds) - v.UsageSeconds
			if remaining < 0 {
				remaining = 0
			}
			v.NextLevelSeconds = remaining
		} else {
			for i, level := range v.AlertLevels {
				if level.Current {
					if i+1 < len(v.AlertLevels) {
						next := v.AlertLevels[i+1]
						v.NextLevel = next.Name
						remaining := int64(next.ThresholdSeconds) - v.UsageSeconds
						if remaining < 0 {
							remaining = 0
						}
						v.NextLevelSeconds = remaining
					} else {
						v.AtMaximumLevel = true
					}
					break
				}
			}
		}
		// Guidance wording comes from the active profile's first SPEAK action.
		for i, level := range appState.AppConfig.AlertLevels {
			if i+1 != v.CurrentLevelIndex {
				continue
			}
			for _, action := range level.Actions {
				if action.Type != "SPEAK_VOICE" || action.Text == "" {
					continue
				}
				v.Guidance = guidanceText(action.Text, v, now)
				break
			}
			break
		}
	}
	return v
}

func guidanceText(template string, v statusView, now time.Time) string {
	repl := strings.NewReplacer(
		"%activity_duration%", speech.Duration(time.Duration(v.UsageSeconds)*time.Second),
		"%username%", v.Username,
		"%profile%", v.Profile,
		"%subject%", v.Subject,
		"%level%", speech.LevelLabel(v.CurrentLevel),
		"%time%", speech.Clock(now),
		"%date%", speech.Date(now),
	)
	return repl.Replace(template)
}

func handleExport(w http.ResponseWriter, r *http.Request, client *opentogg.Client) {
	if client == nil || !client.Enabled() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "OpenTogg is not configured"})
		return
	}
	format := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("format")))
	if format == "" {
		format = "csv"
	}
	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	entries, err := client.ListTimeEntries(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error()})
		return
	}
	filename := fmt.Sprintf("focus-helper-opentogg-entries-%s.%s", time.Now().Format("20060102-150405"), format)
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, filename))
	if format == "json" {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"exported_at": time.Now(),
			"count":       len(entries),
			"entries":     entries,
		})
		return
	}
	if format != "csv" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "format must be csv or json"})
		return
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	cw := csv.NewWriter(w)
	_ = cw.Write([]string{"id", "external_id", "description", "vector", "tags", "started_at", "stopped_at", "duration_seconds"}) //nolint:errcheck
	now := time.Now()
	for _, e := range entries {
		vector := ""
		if e.Vector != nil {
			vector = e.Vector.Name
		}
		tags := make([]string, 0, len(e.Tags))
		for _, t := range e.Tags {
			tags = append(tags, t.Name)
		}
		stop := ""
		var duration int64
		if e.StoppedAt != nil {
			stop = e.StoppedAt.Format(time.RFC3339)
			duration = int64(e.StoppedAt.Sub(e.StartedAt).Seconds())
		} else {
			duration = int64(now.Sub(e.StartedAt).Seconds())
		}
		if duration < 0 {
			duration = 0
		}
		_ = cw.Write([]string{
			strconv.FormatInt(e.ID, 10), e.ExternalID, e.Description, vector,
			strings.Join(tags, " "), e.StartedAt.Format(time.RFC3339), stop,
			strconv.FormatInt(duration, 10),
		})
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		log.Printf("Panel export error: %v", err)
	}
}
