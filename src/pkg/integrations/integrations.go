package integrations

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"time"
)

const (
	DefaultWebhookTimeout = 3 * time.Second
	DefaultRetryBackoff   = 500 * time.Millisecond
	maxAttempts           = 5
	maxResponseLog        = 512
)

// WebhookRequest describes one POST. Retries are extra attempts after the
// first, and a short timeout keeps a dead endpoint from delaying an alert.
type WebhookRequest struct {
	URL          string
	Headers      map[string]string
	Payload      []byte
	Timeout      time.Duration
	Retries      int
	RetryBackoff time.Duration
}

// TriggerWebhook keeps the old API for callers that only have a URL.
func TriggerWebhook(webhookURL string, payload []byte) error {
	return Send(context.Background(), WebhookRequest{URL: webhookURL, Payload: payload})
}

// Send posts the payload, retrying transient failures with linear backoff. It
// returns an error for the caller to log; it never panics or blocks the
// activity loop.
func Send(ctx context.Context, req WebhookRequest) error {
	if req.URL == "" {
		log.Println("Webhook URL not set, skipping.")
		return nil
	}
	if req.Timeout <= 0 {
		req.Timeout = DefaultWebhookTimeout
	}
	if req.RetryBackoff <= 0 {
		req.RetryBackoff = DefaultRetryBackoff
	}
	if req.Retries < 0 {
		req.Retries = 0
	}
	if req.Retries >= maxAttempts {
		req.Retries = maxAttempts - 1
	}

	var lastErr error
	for attempt := 0; attempt <= req.Retries; attempt++ {
		if attempt > 0 {
			wait := req.RetryBackoff * time.Duration(attempt)
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(wait):
			}
		}
		err := sendOnce(ctx, req)
		if err == nil {
			return nil
		}
		lastErr = err
		if IsPermanent(err) {
			return err
		}
		if attempt < req.Retries {
			log.Printf("Webhook attempt %d/%d failed, retrying: %v", attempt+1, req.Retries+1, err)
		}
	}
	return fmt.Errorf("webhook failed after %d attempt(s): %w", req.Retries+1, lastErr)
}

func sendOnce(ctx context.Context, req WebhookRequest) error {
	reqCtx, cancel := context.WithTimeout(ctx, req.Timeout)
	defer cancel()

	httpReq, err := http.NewRequestWithContext(reqCtx, http.MethodPost, req.URL, bytes.NewReader(req.Payload))
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("User-Agent", "focus-helper")
	for key, value := range req.Headers {
		if key == "" || value == "" {
			continue
		}
		httpReq.Header.Set(key, value)
	}

	resp, err := http.DefaultClient.Do(httpReq)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, maxResponseLog))

	if resp.StatusCode >= 200 && resp.StatusCode < 300 {
		log.Printf("Webhook delivered: status %s", resp.Status)
		return nil
	}

	err = fmt.Errorf("webhook returned %s: %s", resp.Status, bytes.TrimSpace(body))
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return err
	}
	// 4xx (other than 429) is permanent: make it non-retryable by wrapping in
	// a sentinel the caller could inspect if needed.
	return permanentError{err}
}

// permanentError marks a failure that must not be retried.
type permanentError struct{ error }

func (e permanentError) Unwrap() error { return e.error }

// IsPermanent reports whether err should not be retried.
func IsPermanent(err error) bool {
	_, ok := err.(permanentError)
	return ok
}
