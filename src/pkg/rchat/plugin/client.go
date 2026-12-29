package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

const (
	acceptJSON   = "application/json"
	errBodyLimit = 512     // bytes of an RChat error body kept in our error
	maxBodyBytes = 1 << 20 // largest RChat answer read
)

// do calls RChat with an optional form or JSON body and decodes the answer
// into out when out is non-nil.
func (p *Plugin) do(ctx context.Context, method, rawURL, bearer string, form url.Values, jsonBody, out any) error {
	var body io.Reader
	contentType := ""
	switch {
	case form != nil:
		body, contentType = strings.NewReader(form.Encode()), "application/x-www-form-urlencoded"
	case jsonBody != nil:
		b, err := json.Marshal(jsonBody)
		if err != nil {
			return err
		}
		body, contentType = bytes.NewReader(b), "application/json"
	}
	req, err := http.NewRequestWithContext(ctx, method, rawURL, body)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", acceptJSON)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if bearer != "" {
		req.Header.Set("Authorization", "Bearer "+bearer)
	}
	raw, err := p.doRequest(req)
	if err != nil || out == nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return fmt.Errorf("%s %s: decode answer: %w", method, requestName(req.URL), err)
	}
	return nil
}

// doRequest sends req and returns the body; any non-2xx answer is an error.
func (p *Plugin) doRequest(req *http.Request) ([]byte, error) {
	resp, err := p.cfg.HTTPClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxBodyBytes))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, fmt.Errorf("%s %s: HTTP %d: %s", req.Method, requestName(req.URL), resp.StatusCode, raw[:min(len(raw), errBodyLimit)])
	}
	return raw, err
}

// requestName is the URL without userinfo or query, safe for logs and errors.
func requestName(u *url.URL) string {
	return u.Scheme + "://" + u.Host + u.Path
}

// agentInfo is the answer of GET /api/agent: who we are and where to call.
type agentInfo struct {
	Data struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	} `json:"data"`
	Links map[string]string `json:"links"`
}

func (a agentInfo) link(name, fallback string) string {
	if l := a.Links[name]; l != "" {
		return l
	}
	return fallback
}

func (p *Plugin) agent(ctx context.Context, conn *Connection) (agentInfo, error) {
	var a agentInfo
	if err := p.do(ctx, http.MethodGet, conn.URL+"/api/agent", conn.Token, nil, nil, &a); err != nil {
		return agentInfo{}, fmt.Errorf("agent: %w", err)
	}
	return a, nil
}

func (p *Plugin) fetchSigningKey(ctx context.Context, conn *Connection, keyURL string) (string, error) {
	var sk struct {
		SigningKey string `json:"signing_key"`
	}
	if err := p.do(ctx, http.MethodGet, keyURL, conn.Token, nil, nil, &sk); err != nil {
		return "", fmt.Errorf("signing key: %w", err)
	}
	// An empty HMAC key would let anyone sign webhooks.
	if sk.SigningKey == "" {
		return "", errors.New("signing key: RChat returned an empty key")
	}
	return sk.SigningKey, nil
}

// ensureWebhook registers our webhook unless RChat already lists its URL.
func (p *Plugin) ensureWebhook(ctx context.Context, conn *Connection, webhooksURL string) error {
	var raw json.RawMessage
	if err := p.do(ctx, http.MethodGet, webhooksURL, conn.Token, nil, nil, &raw); err != nil {
		return fmt.Errorf("list webhooks: %w", err)
	}
	type webhook struct {
		URL string `json:"url"`
	}
	// RChat answers a bare list; {"data": [...]} is accepted too.
	var list []webhook
	if err := json.Unmarshal(raw, &list); err != nil {
		var wrapped struct {
			Data []webhook `json:"data"`
		}
		if err := json.Unmarshal(raw, &wrapped); err != nil {
			return fmt.Errorf("list webhooks: decode answer: %w", err)
		}
		list = wrapped.Data
	}
	for _, h := range list {
		if h.URL == p.cfg.WebhookURL {
			return nil
		}
	}
	body := map[string]any{"url": p.cfg.WebhookURL, "events": WebhookEvents}
	if err := p.do(ctx, http.MethodPost, webhooksURL, conn.Token, nil, body, nil); err != nil {
		return fmt.Errorf("register webhook: %w", err)
	}
	return nil
}
