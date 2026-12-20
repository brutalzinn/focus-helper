package capacity

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"time"
)

// Notifier sends a single best-effort webhook when entering crisis mode.
// It is independent of the action FIFO queue so it can't be delayed by a
// queued sequence, and isn't itself muted by crisis mode.
type Notifier struct {
	URL    string
	Client *http.Client
}

// NewNotifier builds a Notifier. An empty url makes Notify a no-op.
func NewNotifier(url string) *Notifier {
	return &Notifier{URL: url, Client: &http.Client{Timeout: 5 * time.Second}}
}

type crisisPayload struct {
	Mode   Mode      `json:"mode"`
	Reason string    `json:"reason,omitempty"`
	At     time.Time `json:"at"`
}

// NotifyCrisis fires a fire-and-forget POST; failures are logged, never
// retried, and never block the caller.
func (n *Notifier) NotifyCrisis(reason string, at time.Time) {
	if n == nil || n.URL == "" {
		return
	}
	body, err := json.Marshal(crisisPayload{Mode: ModeCrisis, Reason: reason, At: at})
	if err != nil {
		log.Printf("capacity: marshal crisis notification: %v", err)
		return
	}
	go func() {
		resp, err := n.Client.Post(n.URL, "application/json", bytes.NewReader(body))
		if err != nil {
			log.Printf("capacity: crisis notification failed: %v", err)
			return
		}
		resp.Body.Close()
	}()
}
