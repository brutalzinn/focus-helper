package mcp

import (
	"encoding/json"
	"strings"
)

// The MCP protocol (initialize, tools/list, tools/call) on top of the plain JSON-RPC
// methods, so Claude Code and other MCP clients can use focus-helper as a server.
// Each tool is one of the plain methods, called with the tool's arguments as params.

const protocolVersion = "2025-06-18"

type tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func schema(props map[string]any, required ...string) map[string]any {
	if props == nil {
		// A nil map marshals to JSON null, which strict MCP clients reject
		// for inputSchema.properties; an empty object is required instead.
		props = map[string]any{}
	}
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

var (
	str = map[string]any{"type": "string"}
	num = map[string]any{"type": "number"}
)

var tools = []tool{
	{"get_session_info", "Current focus session: subject, duration, hyperfocus level, idle time.", schema(nil)},
	{"get_alert_levels", "Configured alert levels with their index, threshold and tolerance.", schema(nil)},
	{"trigger_alert", "Set and play the next alert level in focus-helper (0 = advisory … 3 = time_critical).", schema(map[string]any{"level_index": num}, "level_index")},
	{"trigger_actions", "Run custom user interactions from an actions array using the profile action schema (SPEAK_VOICE, SOUND, MAGI_DECIDE, webhook, ...).", schema(map[string]any{"actions": actionArraySchema()}, "actions")},
	{"trigger_hyperfocus", "Enter hyperfocus at the named alert level.", schema(map[string]any{"level": str}, "level")},
	{"get_hyperfocus_status", "Whether hyperfocus is active, its level and duration.", schema(nil)},
	{"get_app_status", "focus-helper uptime, activity and configuration.", schema(nil)},
	{"start_session", "Start a focus session, optionally naming its subject.", schema(map[string]any{"subject": str})},
	{"end_session", "End the current focus session.", schema(nil)},
	{"update_session_subject", "Rename what the current session is about.", schema(map[string]any{"subject": str}, "subject")},
	{"get_session_history", "OpenTogg time entries, newest first.", schema(map[string]any{"limit": num, "offset": num})},
	{"get_statistics", "OpenTogg time entry totals.", schema(nil)},
	{"ping", "Report activity now; subject names what is being worked on; passive=true marks automatic/background work.", schema(map[string]any{"subject": str, "passive": map[string]any{"type": "boolean"}})},
	{"get_capacity_status", "Current capacity mode, cooldown state, and context-switch window evaluation.", schema(nil)},
	{"capacity_control", "Change capacity state. action=set_mode sets the daily mode (normal/reduced/crisis) with mode, reason, ttl_seconds. action=ack_cooldown resets alert/repeat state now with source, note. action=record_event records a context-switch ping with key, tier (human/passive).", schema(map[string]any{
		"action":      map[string]any{"type": "string", "enum": []string{"set_mode", "ack_cooldown", "record_event"}},
		"mode":        map[string]any{"type": "string", "enum": []string{"normal", "reduced", "crisis"}},
		"reason":      str,
		"ttl_seconds": num,
		"source":      str,
		"note":        str,
		"key":         str,
		"tier":        map[string]any{"type": "string", "enum": []string{"human", "passive"}},
	}, "action")},
}

func actionArraySchema() map[string]any {
	return map[string]any{
		"type":     "array",
		"minItems": 1,
		"items": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"type":            map[string]any{"type": "string", "enum": []string{"SPEAK_VOICE", "SOUND", "YOUTUBE_AUDIO", "WEBHOOK", "RCHAT_WEBHOOK", "RCHAT_WAKEUP", "MAGI_DECIDE", "STOP"}},
				"enabled":         map[string]any{"type": "boolean"},
				"random_chance":   num,
				"text":            str,
				"scenario":        str,
				"sound_file":      str,
				"volume":          num,
				"rate":            num,
				"voice":           str,
				"start_at":        str,
				"end_at":          str,
				"url":             str,
				"headers":         map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
				"body":            map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
				"channel_id":      str,
				"source_name":     str,
				"conversation_id": str,
				"target":          str,
				"metadata":        map[string]any{"type": "object", "additionalProperties": map[string]any{"type": "string"}},
				"request":         map[string]any{"type": "object"},
				"timeout":         str,
				"retries":         num,
				"retry_backoff":   str,
			},
			"required": []string{"type"},
		},
	}
}

// isNotification is a JSON-RPC message that expects no reply.
func isNotification(req MCPRequest) bool {
	return req.ID == nil && strings.HasPrefix(req.Method, "notifications/")
}

func (s *MCPServer) handleProtocol(req MCPRequest) (MCPResponse, bool) {
	ok := func(result any) (MCPResponse, bool) {
		return MCPResponse{JSONRPC: "2.0", ID: req.ID, Result: result}, true
	}
	switch req.Method {
	case "initialize":
		return ok(map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": "focus-helper", "version": "1.0.0"},
		})
	case "tools/list":
		return ok(map[string]any{"tools": tools})
	case "tools/call":
		return ok(s.callTool(req))
	}
	return MCPResponse{}, false
}

// callTool runs the plain method named by the tool and wraps its result as MCP content.
func (s *MCPServer) callTool(req MCPRequest) map[string]any {
	p, _ := req.Params.(map[string]any)
	name, _ := p["name"].(string)
	known := false
	for _, t := range tools {
		known = known || t.Name == name
	}
	if !known {
		return toolResult("unknown tool: "+name, true)
	}
	args, _ := p["arguments"].(map[string]any)
	if args == nil {
		args = map[string]any{}
	}
	resp := s.handleMethod(MCPRequest{JSONRPC: "2.0", ID: req.ID, Method: name, Params: args})
	if resp.Error != nil {
		return toolResult(resp.Error.Message, true)
	}
	b, _ := json.Marshal(resp.Result)
	return toolResult(string(b), false)
}

func toolResult(text string, isError bool) map[string]any {
	return map[string]any{
		"content": []map[string]any{{"type": "text", "text": text}},
		"isError": isError,
	}
}
