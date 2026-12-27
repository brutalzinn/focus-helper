package actions

import (
	"context"
	"log"
	"net/http"
	"strings"

	"focus-helper/src/pkg/models"
	"focus-helper/src/pkg/rchat"
)

var rchatHTTPTimeout = rchat.DefaultHTTPTimeout

// executeRChatWakeup sends one /wakeup alert through RChat's
// POST /api/custom/messages: channel_id + source_name select the conversation
// and target is the @agent category (or user) woken with the alert.
func executeRChatWakeup(action models.ActionConfig) error {
	if !action.IsEnabled() {
		log.Printf("RChat wakeup action disabled, skipping.")
		return nil
	}
	baseURL := strings.TrimSpace(processText(action.URL))
	channelID := strings.TrimSpace(action.ChannelID)
	token := bearerToken(action.Headers)
	target := strings.TrimSpace(processText(action.Target))
	if baseURL == "" || channelID == "" || token == "" || target == "" {
		log.Printf("RChat wakeup action not configured (url, channel_id, token or target missing), skipping.")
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

	timeout := action.Timeout.Duration
	if timeout <= 0 {
		timeout = rchatHTTPTimeout
	}
	client := &rchat.Client{
		BaseURL: baseURL,
		Token:   token,
		HTTP:    &http.Client{Timeout: timeout},
	}

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	result, err := client.SendWakeup(ctx, rchat.WakeupRequest{
		ChannelID:  channelID,
		SourceName: strings.TrimSpace(action.SourceName),
		Target:     target,
		Text:       text,
		Metadata:   metadata,
	})
	if err != nil {
		log.Printf("RChat wakeup failed: %v", err)
		return err
	}
	log.Printf("RChat wakeup sent: conversation %s message %s", result.ConversationID, result.MessageID)
	return nil
}

func bearerToken(headers map[string]string) string {
	for key, value := range headers {
		if !strings.EqualFold(key, "Authorization") {
			continue
		}
		value = strings.TrimSpace(processText(value))
		if len(value) > 7 && strings.EqualFold(value[:7], "bearer ") {
			return strings.TrimSpace(value[7:])
		}
		return value
	}
	return ""
}
