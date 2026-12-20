package actions

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"sort"
	"strings"
	"time"

	"focus-helper/src/pkg/loggin"
	"focus-helper/src/pkg/magi"
	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/speech"
	"focus-helper/src/pkg/state"
)

var (
	askMagi = magi.Ask
	sayText = speech.SayOptions

	// capacityStatusLine is a test/wiring seam: main.go points it at a closure
	// over the shared capacity.Service so BuildMagiScenario reports the same
	// mode/cooldown/window state the HTTP and MCP adapters see. Nil outside
	// capacity wiring, in which case the line is simply omitted.
	capacityStatusLine func() string
)

// SetCapacityStatusLineFn wires a one-line capacity-mode/cooldown/window
// summary into the Magi scenario prompt.
func SetCapacityStatusLineFn(fn func() string) {
	capacityStatusLine = fn
}

// MagiAvailableTools is included in focus-helper's prompt so the available
// function calls (and their arguments) are visible to Magi in every scenario.
const MagiAvailableTools = "Available function calls (MCP tools): " +
	"trigger_alert(level_index: 0 advisory, 1 caution, 2 warning, 3 time_critical) selects and plays the next alert level in focus-helper; " +
	"trigger_actions(actions: array of profile action objects such as SPEAK_VOICE, SOUND, MAGI_DECIDE) runs custom user interactions; " +
	"log_decision(summary: string) records the decision."

// executeMagiDecision asks Magi what should happen. Magi may execute a
// focus-helper tool through the MCP bridge (e.g. trigger_alert); when it only
// returns guidance, focus-helper speaks that answer.
func magiExplicitlyDisabled() bool {
	if currentAppState == nil || currentAppState.AppConfig == nil {
		return false
	}
	for _, p := range currentAppState.AppConfig.Plugins {
		if strings.EqualFold(strings.TrimSpace(p.Name), "magi") {
			return !p.IsEnabled()
		}
	}
	return false
}

func executeMagiDecision(ctx context.Context, action models.ActionConfig) error {
	if magiExplicitlyDisabled() {
		log.Printf("Magi plugin is disabled; skipping MAGI_DECIDE.")
		loggin.WriteHookEvent(loggin.HookEvent{
			Source: "magi", Event: "MAGI_DECIDE", Tier: currentMagiTier(), Decision: "skips",
			Reason: "magi plugin is disabled in profile",
		})
		return nil
	}
	scenario := strings.TrimSpace(action.Scenario)
	if scenario == "" {
		scenario = strings.TrimSpace(action.Text)
	}
	if scenario != "" {
		scenario = processText(scenario)
		// Custom prompts still carry the real accumulated session state so Magi
		// never decides from stale or missing focus telemetry. If the scenario
		// already has a state section, refresh it with current values.
		if currentAppState != nil {
			full := BuildMagiScenario(currentAppState, "")
			if idx := strings.Index(full, "FOCUS-HELPER DATA:"); idx >= 0 {
				state := full[idx:]
				if cut := strings.Index(scenario, "FOCUS-HELPER DATA:"); cut >= 0 {
					scenario = strings.TrimSpace(scenario[:cut]) + "\n\n" + state
				} else {
					scenario = strings.TrimSpace(scenario) + "\n\n" + state
				}
			}
		}
	} else {
		scenario = BuildMagiScenario(currentAppState, "The user did not stop after the alert.")
	}

	tier := currentMagiTier()
	loggin.WriteHookEvent(loggin.HookEvent{
		Source: "magi", Event: "MAGI_DECIDE", Tier: tier, Decision: "evaluates",
		Reason: "sending scenario to Magi: " + firstLine(scenario),
	})
	log.Printf("[Magi] request: function_calls=[trigger_alert(level_index), trigger_actions(actions), log_decision(summary)] prompt=%q", scenario)
	callCtx, cancel := context.WithTimeout(ctx, magi.Timeout)
	defer cancel()
	decision, err := askMagi(callCtx, scenario)
	if err != nil {
		log.Printf("[Magi] request failed: %v", err)
		loggin.WriteHookEvent(loggin.HookEvent{
			Source: "magi", Event: "MAGI_DECIDE", Tier: tier, Decision: "executes",
			Reason: fmt.Sprintf("safe fallback SPEAK_VOICE after Magi request failed: %v", err),
		})
		fallback := magiFallbackText(currentAppState)
		if sayErr := sayText(fallback, speechOptions(action)); sayErr != nil {
			log.Printf("[Magi] fallback speech failed: %v", sayErr)
		}
		return fmt.Errorf("magi decide: %w", err)
	}
	if decision.Action != "" {
		log.Printf("[Magi] response: status=%s rounds=%d function_call=%s executed=%v answer=%q summary=%q",
			decision.Status, decision.Rounds, decision.Action, decision.Executed, decision.Answer, decision.Summary)
	} else {
		log.Printf("[Magi] response: status=%s rounds=%d answer=%q summary=%q",
			decision.Status, decision.Rounds, decision.Answer, decision.Summary)
	}

	if decision.Executed && decision.Action != "" {
		loggin.WriteHookEvent(loggin.HookEvent{
			Source: "magi", Event: "MAGI_DECIDE", Tier: tier, Decision: "executes",
			Reason: fmt.Sprintf("Magi executed %s (%s, rounds=%d)", decision.Action, decision.Status, decision.Rounds),
		})
		log.Printf("Magi executed %s in focus-helper; skipping spoken fallback.", decision.Action)
		return nil
	}
	// Some model replies put a tool name in answer/action without structured
	// tool_calls (e.g. answer="trigger_actions"), so the tool never ran. Never
	// speak a bare tool name or log a silent suppression: run a safe SPEAK_VOICE
	// fallback built from the real accumulated session state.
	toolName := strings.TrimSpace(decision.Action)
	if toolName == "" {
		toolName = toolNameFromAnswer(decision.Answer)
	}
	if decision.Status == "consensus" && toolName != "" {
		fallback := magiFallbackText(currentAppState)
		loggin.WriteHookEvent(loggin.HookEvent{
			Source: "magi", Event: "MAGI_DECIDE", Tier: tier, Decision: "executes",
			Reason: fmt.Sprintf("safe fallback SPEAK_VOICE after unexecuted tool %q without structured tool_calls", toolName),
		})
		log.Printf("Magi returned tool %q without structured tool_calls; speaking safe fallback.", toolName)
		return sayText(fallback, speechOptions(action))
	}
	text := strings.TrimSpace(decision.Answer)
	if text == "" {
		text = strings.TrimSpace(decision.Summary)
	}
	if decision.Action != "" {
		loggin.WriteHookEvent(loggin.HookEvent{
			Source: "magi", Event: "MAGI_DECIDE", Tier: tier, Decision: "suppresses",
			Reason: fmt.Sprintf("proposed %s was not executed (%s)", decision.Action, decision.Status),
		})
	} else if decision.Status == "veto" || decision.Status == "deadlock" {
		loggin.WriteHookEvent(loggin.HookEvent{
			Source: "magi", Event: "MAGI_DECIDE", Tier: tier, Decision: "suppresses",
			Reason: strings.TrimSpace(decision.Summary),
		})
	} else {
		loggin.WriteHookEvent(loggin.HookEvent{
			Source: "magi", Event: "MAGI_DECIDE", Tier: tier, Decision: "suppresses",
			Reason: "no tool action executed; spoken guidance: " + text,
		})
	}
	if text == "" {
		// Magi returned no action, no answer, and no summary: never leave the
		// user with silence after an alert fired MAGI_DECIDE.
		text = magiFallbackText(currentAppState)
		loggin.WriteHookEvent(loggin.HookEvent{
			Source: "magi", Event: "MAGI_DECIDE", Tier: tier, Decision: "executes",
			Reason: "safe fallback SPEAK_VOICE: Magi returned no action, answer, or summary",
		})
	}
	return sayText(text, speechOptions(action))
}

func toolNameFromAnswer(answer string) string {
	trimmed := strings.TrimSpace(answer)
	if trimmed == "" {
		return ""
	}
	if strings.HasPrefix(trimmed, "{") {
		var obj map[string]any
		if json.Unmarshal([]byte(trimmed), &obj) == nil {
			for _, key := range []string{"tool_name", "tool", "name", "action", "answer"} {
				if v, ok := obj[key].(string); ok {
					if name := toolNameFromAnswer(v); name != "" {
						return name
					}
				}
			}
		}
	}
	candidate := strings.ToLower(trimmed)
	candidate = strings.Trim(candidate, " \t\r\n\"'`.,;:!")
	if i := strings.IndexAny(candidate, "({["); i > 0 {
		candidate = strings.TrimSpace(candidate[:i])
	}
	if candidate == "" || strings.ContainsAny(candidate, " \t\r\n") {
		return ""
	}
	known := map[string]bool{
		"trigger_actions": true, "trigger_alert": true, "log_decision": true,
		"speak_voice": true, "sound": true, "youtube_audio": true,
		"webhook": true, "rchat_webhook": true, "magi_decide": true,
		"stop": true, "notify_user": true,
	}
	if known[candidate] {
		return candidate
	}
	// Generic snake_case tool identifier without structured tool_calls.
	if strings.Contains(candidate, "_") {
		valid := true
		for i, r := range candidate {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9' && i > 0) || r == '_') {
				valid = false
				break
			}
		}
		if valid {
			return candidate
		}
	}
	return ""
}

func magiFallbackText(appState *state.AppState) string {
	subject := "General Use"
	var duration time.Duration
	if appState != nil {
		if s := strings.TrimSpace(appState.Subject()); s != "" {
			subject = s
		}
		if !appState.UsageStart().IsZero() {
			duration = appState.UsageDurationAt(time.Now())
		}
	}
	if duration > 0 {
		return fmt.Sprintf("You have been focused on %s for %s. Take a slow breath and look away from the screen for a moment.", subject, speech.Duration(duration))
	}
	return "Take a slow breath and look away from the screen for a moment."
}

func currentMagiTier() string {
	if currentAppState != nil && currentAppState.Hyperfocus != nil && currentAppState.Hyperfocus.Level != "" {
		return currentAppState.Hyperfocus.Level
	}
	return "normal"
}

func firstLine(text string) string {
	line := strings.TrimSpace(strings.SplitN(text, "\n", 2)[0])
	if len(line) > 200 {
		return line[:200] + "..."
	}
	return line
}

// BuildMagiScenario writes the complete focus-helper state for Magi: the
// event headline, user/profile, session, focus/hyperfocus timers, subjects,
// alert levels, repeat state and available function calls. It is used for every
// MAGI_DECIDE prompt.
func BuildMagiScenario(appState *state.AppState, headline string) string {
	now := time.Now()
	username := "the operator"
	profile := ""
	timeLocation := ""
	subject := "General Use"
	usageDuration := time.Duration(0)
	idleDuration := time.Duration(0)
	usageStart := time.Time{}
	lastActivity := time.Time{}
	lastHuman := time.Time{}
	sessionID := "none"
	hyperfocusLevel := "normal operation"
	hyperfocusStart := time.Time{}
	currentAlertIndex := -1
	humanSubjects := map[string]int{}
	passiveSubjects := map[string]int{}
	maxEnabledIndex := -1
	currentLevelName := ""
	var alertLines []string

	if appState != nil {
		if cfg := appState.AppConfig; cfg != nil {
			if cfg.Username != "" {
				username = cfg.Username
			}
			profile = cfg.ProfileName
			timeLocation = cfg.TimeLocation
			if loc, err := time.LoadLocation(cfg.TimeLocation); err == nil {
				now = now.In(loc)
			}
			for i, level := range cfg.AlertLevels {
				if level.Enabled {
					maxEnabledIndex = i
				}
				if i == appState.CurrentAlertIndex() {
					currentLevelName = level.Level
				}
				line := fmt.Sprintf("  - [%d] %s enabled=%v threshold=%s tolerance=%v",
					i, level.Level, level.Enabled, level.Threshold.Duration, level.Tolerance)
				if level.Repeat != nil {
					line += fmt.Sprintf(" repeat{interval=%s backoff=%v max_interval=%s max_repeats=%d}",
						level.Repeat.Interval.Duration, level.Repeat.BackoffFactor,
						level.Repeat.MaxInterval.Duration, level.Repeat.MaxRepeats)
				}
				if at, ok := appState.TriggeredAt(i); ok {
					line += fmt.Sprintf(" last_triggered=%s repeats=%d", at.Format(time.RFC3339), appState.RepeatCount(i))
				}
				alertLines = append(alertLines, line)
			}
		}
		if s := appState.Subject(); s != "" {
			subject = s
		}
		usageStart = appState.UsageStart()
		if !usageStart.IsZero() {
			usageDuration = appState.UsageDurationAt(time.Now())
		}
		lastActivity = appState.LastActivityTime
		lastHuman = appState.LastHumanActivityTime
		if !lastHuman.IsZero() {
			idleDuration = time.Since(lastHuman)
		}
		if appState.CurrentSessionID != "" {
			sessionID = appState.CurrentSessionID
		}
		if appState.Hyperfocus != nil {
			if appState.Hyperfocus.Level != "" {
				hyperfocusLevel = appState.Hyperfocus.Level
			}
			hyperfocusStart = appState.Hyperfocus.StartTime
		}
		currentAlertIndex = appState.CurrentAlertIndex()
		humanSubjects, passiveSubjects, _ = appState.SubjectSnapshot()

	}

	var b strings.Builder
	b.WriteString(strings.TrimSpace(headline))
	b.WriteString("\n\nDECISION RULES:\n")
	if currentAlertIndex >= 0 && maxEnabledIndex >= 0 && currentAlertIndex >= maxEnabledIndex {
		if currentLevelName == "" {
			currentLevelName = speech.LevelLabel(fmt.Sprint(currentAlertIndex))
		}
		fmt.Fprintf(&b, "- The current alert level is already the maximum (%s). Do not escalate higher.\n", currentLevelName)
		b.WriteString("- Choose one: replay the current alert with trigger_alert, run a custom calm interaction with trigger_actions, or put one short calm sentence in answer.\n")
	} else {
		b.WriteString("- Decide the next alert level: choose trigger_alert for the next level, trigger_actions for a custom calm interaction, or put one short calm sentence in answer.\n")
	}
	b.WriteString("- Do not abstain. Vote AFFIRMATIVE for your chosen recommendation.\n")
	b.WriteString("- This request is stateless: use only this prompt now and never remember or register it for future requests.\n")
	b.WriteString("- Tool argument shapes (MUST match exactly):\n")
	b.WriteString("  trigger_alert args: {\"level_index\": 0}  (0 advisory, 1 caution, 2 warning, 3 time_critical)\n")
	b.WriteString("  trigger_actions args: {\"actions\": [{\"type\": \"SPEAK_VOICE\", \"text\": \"one short calm sentence\"}]}\n")
	b.WriteString("  actions MUST be a JSON array of objects each with a \"type\" field. NEVER send a string or bare action name.\n")
	b.WriteString("  log_decision args: {\"summary\": \"one line\"}\n")
	b.WriteString("- Example response: {\"verdict\":\"AFFIRMATIVE\",\"confidence\":85,\"answer\":\"Take a short break.\",\"reasoning\":\"brief reason\",\"action\":{\"tool_name\":\"trigger_actions\",\"args\":{\"actions\":[{\"type\":\"SPEAK_VOICE\",\"text\":\"Take a slow breath and look away from the screen.\"}]}}}\n\n")
	b.WriteString("FOCUS-HELPER DATA:\n")
	fmt.Fprintf(&b, "- profile=%q username=%q time_location=%q\n", profile, username, timeLocation)
	fmt.Fprintf(&b, "- current_time=%s (%s)\n", now.Format(time.RFC3339), speech.Clock(now))
	fmt.Fprintf(&b, "- session_id=%s subject=%q continuous_focus=%s (%s) usage_started=%s\n",
		sessionID, subject, usageDuration.Round(time.Second), speech.Duration(usageDuration), fmtTimestamp(usageStart))
	fmt.Fprintf(&b, "- last_activity=%s last_human_activity=%s idle=%s\n",
		fmtTimestamp(lastActivity), fmtTimestamp(lastHuman), idleDuration.Round(time.Second))
	fmt.Fprintf(&b, "- hyperfocus_level=%q hyperfocus_start=%s hyperfocus_duration=%s current_alert_index=%d current_alert_level=%q max_enabled_alert_index=%d is_maximum_alert_level=%v\n",
		hyperfocusLevel, fmtTimestamp(hyperfocusStart), fmtDurationSince(hyperfocusStart, time.Now()),
		currentAlertIndex, currentLevelName, maxEnabledIndex, currentAlertIndex >= 0 && maxEnabledIndex >= 0 && currentAlertIndex >= maxEnabledIndex)
	fmt.Fprintf(&b, "- human_subject_frequencies=%s\n", formatCounts(humanSubjects))
	fmt.Fprintf(&b, "- passive_subject_frequencies=%s\n", formatCounts(passiveSubjects))
	b.WriteString("- alert_levels:\n")
	if len(alertLines) == 0 {
		b.WriteString("  - none\n")
	} else {
		b.WriteString(strings.Join(alertLines, "\n") + "\n")
	}
	b.WriteString("- telemetry_source: OpenTogg (vector Focus Helper) + built-in focus-time file (OpenTogg optional)\n")
	if capacityStatusLine != nil {
		if line := strings.TrimSpace(capacityStatusLine()); line != "" {
			fmt.Fprintf(&b, "- %s\n", line)
		}
	}
	fmt.Fprintf(&b, "- %s\n", MagiAvailableTools)
	return b.String()
}

func fmtTimestamp(t time.Time) string {
	if t.IsZero() {
		return "never"
	}
	return t.Format(time.RFC3339)
}

func fmtDurationSince(start, now time.Time) string {
	if start.IsZero() {
		return "0s"
	}
	d := now.Sub(start)
	if d < 0 {
		d = 0
	}
	return d.Round(time.Second).String()
}

func formatCounts(m map[string]int) string {
	if len(m) == 0 {
		return "{}"
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%q=%d", k, m[k]))
	}
	return "{" + strings.Join(parts, ", ") + "}"
}
