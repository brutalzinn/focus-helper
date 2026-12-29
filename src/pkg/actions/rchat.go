package actions

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/rchat"
	"focus-helper/src/pkg/rchat/plugin"
)

var rchatHTTPTimeout = rchat.DefaultHTTPTimeout

// RChatPlugin is the connected RChat agent plugin (src/pkg/rchat/plugin.Plugin).
type RChatPlugin interface {
	Connected() *plugin.Connection
	RememberWakeup(conversationID string, at time.Time)
	ConnectURL() string
}

var rchatPlugin RChatPlugin

// SetRChatPlugin wires the plugin (main.go). nil disables RCHAT_WAKEUP.
func SetRChatPlugin(p RChatPlugin) { rchatPlugin = p }

// executeRChatWakeup sends one /wakeup alert as the RChat plugin agent through
// POST /api/custom/messages: conversation_id, or channel_id + source_name,
// selects the conversation and target is the @agent category (or user) woken
// with the alert. A request object replaces all of these: it is the route's
// exact body (see rchatRequestBody).
func executeRChatWakeup(action models.ActionConfig) error {
	if !action.IsEnabled() {
		log.Printf("RChat wakeup action disabled, skipping.")
		return nil
	}
	if rchatPlugin == nil {
		log.Printf("RChat plugin not configured (FOCUSHELPER_RCHAT_OAUTH_CLIENT_ID), skipping.")
		return nil
	}
	conn := rchatPlugin.Connected()
	if conn == nil {
		log.Printf("RChat plugin not connected; connect at %s, skipping.", rchatPlugin.ConnectURL())
		return nil
	}
	if len(action.Request) > 0 {
		return postRChatRequest(conn, action)
	}
	conversationID := strings.TrimSpace(action.ConversationID)
	channelID := strings.TrimSpace(action.ChannelID)
	target := strings.TrimSpace(processText(action.Target))
	if (conversationID == "" && channelID == "") || target == "" {
		log.Printf("RChat wakeup action not configured (conversation_id or channel_id and target missing), skipping.")
		return nil
	}
	text := strings.TrimSpace(processText(action.Text))
	if text == "" {
		text = "Hyperfocus alert. Take a break now."
	}
	metadata := make(map[string]string, len(action.Metadata))
	for key, value := range action.Metadata {
		metadata[key] = processText(value)
	}

	client, timeout := rchatClient(conn, action)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result, err := client.SendWakeup(ctx, rchat.WakeupRequest{
		ConversationID: conversationID,
		ChannelID:      channelID,
		SourceName:     strings.TrimSpace(action.SourceName),
		Target:         target,
		Text:           text,
		Metadata:       metadata,
	})
	if err != nil {
		log.Printf("RChat wakeup failed: %v", err)
		return err
	}
	rchatPlugin.RememberWakeup(result.ConversationID, time.Now())
	log.Printf("RChat wakeup sent: conversation %s message %s", result.ConversationID, result.MessageID)
	return nil
}

// postRChatRequest posts action.Request as the plugin agent and remembers every
// conversation it reached.
func postRChatRequest(conn *plugin.Connection, action models.ActionConfig) error {
	client, timeout := rchatClient(conn, action)
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result, err := client.SendMessage(ctx, rchatRequestBody(action.Request))
	if err != nil {
		log.Printf("RChat wakeup failed: %v", err)
		return err
	}
	now := time.Now()
	for _, id := range result.ConversationIDs {
		rchatPlugin.RememberWakeup(id, now)
	}
	log.Printf("RChat wakeup sent: conversations %s", strings.Join(result.ConversationIDs, ", "))
	return nil
}

func rchatClient(conn *plugin.Connection, action models.ActionConfig) (*rchat.Client, time.Duration) {
	timeout := action.Timeout.Duration
	if timeout <= 0 {
		timeout = rchatHTTPTimeout
	}
	return &rchat.Client{
		BaseURL: conn.URL,
		Token:   conn.Token,
		HTTP:    &http.Client{Timeout: timeout},
	}, timeout
}

// rchatRequestBody copies request with the %vars% of its string values expanded
// and /wakeup put before a content that is not already a slash command.
func rchatRequestBody(request map[string]any) map[string]any {
	body := expandValue(request).(map[string]any)
	if content, _ := body["content"].(string); content != "" && !strings.HasPrefix(content, "/") {
		body["content"] = "/wakeup " + content
	}
	return body
}

// expandValue deep-copies a decoded JSON value, expanding %vars% in its strings
// (object keys are kept as they are).
func expandValue(value any) any {
	switch v := value.(type) {
	case string:
		return processText(v)
	case map[string]any:
		out := make(map[string]any, len(v))
		for key, item := range v {
			out[key] = expandValue(item)
		}
		return out
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = expandValue(item)
		}
		return out
	default:
		return v
	}
}
