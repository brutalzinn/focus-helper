// Package rchat posts /wakeup alerts through RChat's custom-message route
// (POST /api/custom/messages) using a Bearer token (the plugin agent's).
package rchat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	DefaultHTTPTimeout = 5 * time.Second
	maxResponseLog     = 512
	maxResponseBytes   = 4 << 20 // a tags reply lists one entry per conversation
)

// WakeupRequest is one /wakeup alert for POST /api/custom/messages. It goes to
// the existing ConversationID when set, else to ChannelID + SourceName.
type WakeupRequest struct {
	ConversationID string
	ChannelID      string
	SourceName     string
	Target         string            // agent category, user name or user external id; multiple: "Hiperfoco,@Alertas"
	Text           string            // alert text (no leading /wakeup needed)
	Metadata       map[string]string // merged into the message metadata on RChat
}

// WakeupResult is the 201 data of POST /api/custom/messages.
type WakeupResult struct {
	ConversationID      string
	MessageID           string
	ConversationCreated bool
	ConversationIDs     []string // every conversation posted to; several when sent by tags
}

// Client calls RChat with a Bearer token.
type Client struct {
	BaseURL string // https://chatme.rchat.tech
	Token   string
	HTTP    *http.Client
}

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: DefaultHTTPTimeout}
}

// Content builds the /wakeup command for the request.
func (r WakeupRequest) Content() string {
	content := strings.TrimSpace(r.Text)
	if content == "" {
		content = "Hyperfocus alert. Take a break now."
	}
	if !strings.HasPrefix(content, "/wakeup") {
		content = "/wakeup " + content
	}
	if target := strings.TrimSpace(r.Target); target != "" {
		content += " @" + strings.TrimPrefix(target, "@")
	}
	return content
}

// SendWakeup posts one /wakeup message and decodes the 201 response.
func (c *Client) SendWakeup(ctx context.Context, req WakeupRequest) (WakeupResult, error) {
	payload := map[string]any{"content": req.Content()}
	if req.ConversationID != "" {
		payload["conversation_id"] = req.ConversationID
	} else {
		payload["channel_id"] = req.ChannelID
		payload["source_name"] = req.SourceName
	}
	if len(req.Metadata) > 0 {
		payload["metadata"] = req.Metadata
	}
	return c.SendMessage(ctx, payload)
}

// SendMessage posts body as is to POST /api/custom/messages and decodes the 201
// response.
func (c *Client) SendMessage(ctx context.Context, body map[string]any) (WakeupResult, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return WakeupResult{}, fmt.Errorf("rchat: marshal request: %w", err)
	}

	url := strings.TrimRight(strings.TrimSpace(c.BaseURL), "/") + "/api/custom/messages"
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return WakeupResult{}, fmt.Errorf("rchat: build request: %w", err)
	}
	httpReq.Header.Set("Accept", "application/json")
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "focus-helper")
	if c.Token != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.Token)
	}

	resp, err := c.httpClient().Do(httpReq)
	if err != nil {
		return WakeupResult{}, fmt.Errorf("rchat: POST /api/custom/messages: %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return WakeupResult{}, fmt.Errorf("rchat: POST /api/custom/messages returned %s: %s", resp.Status, truncate(raw, maxResponseLog))
	}

	var decoded struct {
		Data struct {
			ConversationID      string `json:"conversation_id"`
			MessageID           string `json:"message_id"`
			ConversationCreated bool   `json:"conversation_created"`
			Messages            []struct {
				ConversationID string `json:"conversation_id"`
			} `json:"messages"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		return WakeupResult{}, fmt.Errorf("rchat: decode response: %w", err)
	}
	result := WakeupResult{
		ConversationID:      decoded.Data.ConversationID,
		MessageID:           decoded.Data.MessageID,
		ConversationCreated: decoded.Data.ConversationCreated,
	}
	if result.ConversationID != "" {
		result.ConversationIDs = append(result.ConversationIDs, result.ConversationID)
	}
	for _, message := range decoded.Data.Messages {
		if message.ConversationID != "" {
			result.ConversationIDs = append(result.ConversationIDs, message.ConversationID)
		}
	}
	return result, nil
}

func truncate(b []byte, n int) string {
	if len(b) > n {
		b = b[:n]
	}
	return strings.TrimSpace(string(b))
}
