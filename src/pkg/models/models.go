package models

import (
	"encoding/json"
	"fmt"
	"time"
)

type ActionType string

type Duration struct {
	time.Duration
}

const (
	ActionYoutubeAudio ActionType = "YOUTUBE_AUDIO"
	ActionSound        ActionType = "SOUND"
	ActionStop         ActionType = "STOP"
	ActionSpeak        ActionType = "SPEAK_VOICE"
	ActionWebHook      ActionType = "WEBHOOK"
	ActionRChatWebhook ActionType = "RCHAT_WEBHOOK"
	ActionRChatWakeup  ActionType = "RCHAT_WAKEUP"
	ActionMagiDecision ActionType = "MAGI_DECIDE"
)

type ActionConfig struct {
	Type         ActionType `json:"type"`
	Enabled      *bool      `json:"enabled,omitempty"`
	RandomChance float64    `json:"random_chance,omitempty"`
	SoundFile    string     `json:"sound_file,omitempty"`
	Volume       float64    `json:"volume,omitempty"` // 0..1 clip volume; other audio is ducked during playback
	Text         string     `json:"text,omitempty"`
	Scenario     string     `json:"scenario,omitempty"` // MAGI_DECIDE prompt; empty builds one from app state
	StartAt      string     `json:"start_at,omitempty"`
	EndAt        string     `json:"end_at,omitempty"`

	// Speech overrides. Zero means "inherit from the profile's speech block".
	Rate  float32 `json:"rate,omitempty"`
	Voice string  `json:"voice,omitempty"`

	// Webhook options. Zero values use safe defaults.
	URL          string            `json:"url,omitempty"`
	Headers      map[string]string `json:"headers,omitempty"`
	Body         map[string]string `json:"body,omitempty"`
	Timeout      Duration          `json:"timeout,omitempty"`
	Retries      int               `json:"retries,omitempty"`
	RetryBackoff Duration          `json:"retry_backoff,omitempty"`

	// RChat wakeup options (RCHAT_WAKEUP): the RChat URL and token come from the
	// OAuth plugin connection (src/pkg/rchat/plugin). The conversation is either
	// channel_id + source_name or an existing conversation_id, which wins when
	// both are set. target is the @agent category (or user) appended to the
	// /wakeup command, metadata goes on the message.
	ChannelID      string            `json:"channel_id,omitempty"`
	SourceName     string            `json:"source_name,omitempty"`
	ConversationID string            `json:"conversation_id,omitempty"`
	Target         string            `json:"target,omitempty"`
	Metadata       map[string]string `json:"metadata,omitempty"`

	// Request is the exact RChat POST /api/custom/messages body (RCHAT_WAKEUP).
	// When set it replaces the RChat fields above: %vars% are expanded in its
	// string values and content gets a /wakeup prefix unless it starts with "/".
	Request map[string]any `json:"request,omitempty"`
}

// IsEnabled reports whether the action should run. Missing enabled means true.
func (a ActionConfig) IsEnabled() bool {
	return a.Enabled == nil || *a.Enabled
}

// SpeechConfig holds profile-wide speech defaults. Actions may override them.
type SpeechConfig struct {
	Engine string  `json:"engine,omitempty"` // goboeing (default) or say (macOS)
	Voice  string  `json:"voice,omitempty"`  // used by /usr/bin/say
	Rate   float32 `json:"rate,omitempty"`   // 1.0 = normal
	Volume float64 `json:"volume,omitempty"` // 0..1 clip volume; other audio is ducked during playback
}

// PassiveActivityConfig separates background work (test runners, agents,
// hooks) from human input. Passive pings still name the subject, but they do
// not keep the human idle clock alive and count only usage_weight toward the
// alert threshold.
type PassiveActivityConfig struct {
	Enabled         *bool    `json:"enabled,omitempty"`
	SubjectPatterns []string `json:"subject_patterns,omitempty"`
	UsageWeight     *float64 `json:"usage_weight,omitempty"`
}

// DefaultPassiveSubjectPatterns are substrings (case-insensitive) that name
// background work rather than a person at the keyboard.
func DefaultPassiveSubjectPatterns() []string {
	return []string{"qa-runner", "perf-watch", "gps-router", "test-runner", "ci-runner"}
}

func (c *Config) PassiveActivityEnabled() bool {
	if c == nil || c.PassiveActivity.Enabled == nil {
		return true
	}
	return *c.PassiveActivity.Enabled
}

func (c *Config) PassiveSubjectPatterns() []string {
	if c == nil || len(c.PassiveActivity.SubjectPatterns) == 0 {
		return DefaultPassiveSubjectPatterns()
	}
	return c.PassiveActivity.SubjectPatterns
}

func (c *Config) PassiveUsageWeight() float64 {
	if c == nil || c.PassiveActivity.UsageWeight == nil {
		return 0
	}
	w := *c.PassiveActivity.UsageWeight
	if w < 0 {
		return 0
	}
	if w > 1 {
		return 1
	}
	return w
}

// CapacityConfig tunes context-switch fatigue weighting, cooldown
// enforcement, and where capacity-mode state persists. All fields are
// optional pointers so an empty block keeps the defaults below.
type CapacityConfig struct {
	ContextWindow     *Duration `json:"context_window,omitempty"`      // sliding window for distinct-context fatigue, default 15m
	CooldownQuiet     *Duration `json:"cooldown_quiet,omitempty"`      // quiet time with no pings before alert state resets, default 10m
	ReducedModeFactor *float64  `json:"reduced_mode_factor,omitempty"` // threshold scale in "reduced" mode, default 0.5
	CrisisWebhookURL  string    `json:"crisis_webhook_url,omitempty"`  // optional POST target fired once on entering crisis mode
	RuntimeStateFile  string    `json:"runtime_state_file,omitempty"`  // persisted capacity-mode JSON; empty uses the config dir default
}

func (c *Config) CapacityContextWindow() time.Duration {
	if c == nil || c.Capacity.ContextWindow == nil {
		return 15 * time.Minute
	}
	return c.Capacity.ContextWindow.Duration
}

func (c *Config) CapacityCooldownQuiet() time.Duration {
	if c == nil || c.Capacity.CooldownQuiet == nil {
		return 10 * time.Minute
	}
	return c.Capacity.CooldownQuiet.Duration
}

func (c *Config) CapacityReducedModeFactor() float64 {
	if c == nil || c.Capacity.ReducedModeFactor == nil {
		return 0.5
	}
	f := *c.Capacity.ReducedModeFactor
	if f <= 0 || f > 1 {
		return 0.5
	}
	return f
}

// RepeatConfig controls what happens after an alert level has already fired.
// Without it, the legacy threshold/tolerance behaviour is kept.
type RepeatConfig struct {
	Interval      Duration               `json:"interval,omitempty"`
	BackoffFactor float64                `json:"backoff_factor,omitempty"`
	MaxInterval   Duration               `json:"max_interval,omitempty"`
	MaxRepeats    int                    `json:"max_repeats,omitempty"` // 0 = unlimited
	Sequences     []ActionSequenceConfig `json:"sequences,omitempty"`   // rotated on each repeat
}

type ActionSequenceConfig struct {
	Actions []ActionConfig `json:"actions"`
}

type AlertLevel struct {
	Enabled   bool           `json:"enabled"`
	Level     string         `json:"level"`
	Tolerance float64        `json:"tolerance"`
	Threshold Duration       `json:"threshold"`
	Actions   []ActionConfig `json:"actions"`
	Repeat    *RepeatConfig  `json:"repeat,omitempty"`
}

type HyperfocusState struct {
	Level     string    /// determina o nivel do hiperfoco
	StartTime time.Time /// hora de inicio do hiperfoco
	EndTime   time.Time /// hora de fim do hiperfoco
}

type MiscConfig struct {
	WarnedThresholds map[time.Duration]bool
}

type Session struct {
	ID        string    `json:"id"`
	Subject   string    `json:"subject"`
	StartTime time.Time `json:"start_time"`
	EndTime   time.Time `json:"end_time"`
	IsActive  bool      `json:"is_active"`
}

type Config struct {
	ProfileName            string            `json:"name"`
	HyperfocusAssociations map[string]string `json:"hyperfocus_associations"`
	DEBUG                  bool              `json:"debug"`
	TimeLocation           string            `json:"time_location"`
	HyperfocusMinDuration  Duration          `json:"hyperfocus_min_duration"`
	Username               string            `json:"username"`
	IdleTimeout            Duration          `json:"idle_timeout"`
	ActivityCheckRate      Duration          `json:"activity_check_rate"`
	LogFile                string            `json:"log_file"`
	Misc                   MiscConfig        `json:"misc"`
	AlertLevels            []AlertLevel      `json:"alert_levels"`

	Speech          SpeechConfig          `json:"speech,omitempty"`
	PassiveActivity PassiveActivityConfig `json:"passive_activity,omitempty"`
	Capacity        CapacityConfig        `json:"capacity,omitempty"`

	MCPServerEnabled bool `json:"mcp_server_enabled"` // true enables MCP server
	MCPServerPort    int  `json:"mcp_server_port"`    // MCP server port

	// FocusTimeFile is the built-in plain-text time tracker path. Empty uses
	// ~/.local/state/focushelper/focus-time.txt (or FOCUSHELPER_FOCUS_TIME_FILE).
	FocusTimeFile    string `json:"focus_time_file,omitempty"`
	TimeTrackingFile string `json:"time_tracking_file,omitempty"`

	Plugins []PluginConfig `json:"plugins,omitempty"` // optional processes started and stopped with focus-helper
}

// PluginConfig is a plugin process (goboeing, goyoutube, magi, ...) that
// focus-helper may run. Relative command and dir are relative to the
// focushelper binary's folder. Plugins are optional; disabled ones are skipped.
type PluginConfig struct {
	Name    string   `json:"name"`
	Command string   `json:"command"`
	Args    []string `json:"args,omitempty"`
	Dir     string   `json:"dir,omitempty"`
	Enabled *bool    `json:"enabled,omitempty"`
}

// IsEnabled reports whether the plugin should be launched. Missing enabled
// means true, matching existing profiles.
func (p PluginConfig) IsEnabled() bool {
	return p.Enabled == nil || *p.Enabled
}

func (d *Duration) UnmarshalJSON(b []byte) (err error) {
	if len(b) == 0 {
		return nil
	}
	if b[0] == '"' {
		if len(b) < 2 {
			return fmt.Errorf("invalid duration %q", string(b))
		}
		sd := string(b[1 : len(b)-1])
		d.Duration, err = time.ParseDuration(sd)
		return
	}
	var id int64
	id, err = json.Number(string(b)).Int64()
	d.Duration = time.Duration(id)
	return
}

func (d Duration) MarshalJSON() (b []byte, err error) {
	return []byte(fmt.Sprintf(`"%s"`, d.String())), nil
}
