package plugin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	// SignatureWindow is RChat's replay window for X-Webhook-Timestamp.
	SignatureWindow = 5 * time.Minute
	// PendingTTL is how long a sent /wakeup can still be confirmed.
	PendingTTL = time.Hour

	maxWebhookBytes = 64 << 10
	maxSeen         = 256
	seenTTL         = 10 * time.Minute
)

// Confirmation is the part of a wakeup.confirmed event focus-helper acts on.
type Confirmation struct {
	ID             string
	UserName       string
	ConversationID string
	ConfirmedAt    string
}

type webhookEnvelope struct {
	ID    string `json:"id"`
	Event string `json:"event"`
	Data  struct {
		Confirmation struct {
			ID          string `json:"id"`
			ConfirmedAt string `json:"confirmed_at"`
		} `json:"confirmation"`
		User struct {
			Name string `json:"name"`
		} `json:"user"`
		Conversation *struct {
			ID string `json:"id"`
		} `json:"conversation"`
	} `json:"data"`
}

// RememberWakeup records a /wakeup sent to conversationID, so its
// wakeup.confirmed counts as an ACK for PendingTTL.
func (p *Plugin) RememberWakeup(conversationID string, at time.Time) {
	if conversationID == "" {
		return
	}
	p.mu.Lock()
	p.pending[conversationID] = at
	p.mu.Unlock()
}

func (p *Plugin) handleWebhook(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBytes))
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	conn := p.Connected()
	if conn == nil {
		http.Error(w, "not connected", http.StatusServiceUnavailable)
		return
	}
	// RChat adds the JWT to plugin-owned webhooks; when present it must be valid.
	if auth := r.Header.Get("Authorization"); auth != "" {
		scheme, token, _ := strings.Cut(auth, " ")
		if !strings.EqualFold(scheme, "Bearer") || p.verifyServiceToken(r.Context(), token) == nil {
			http.Error(w, "invalid token", http.StatusUnauthorized)
			return
		}
	}
	now := p.now()
	if !validSignature(conn.SigningKey, r.Header.Get("X-Webhook-Signature"), r.Header.Get("X-Webhook-Timestamp"), body, now) {
		http.Error(w, "invalid signature", http.StatusUnauthorized)
		return
	}
	var env webhookEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	delivery := r.Header.Get("X-Webhook-Delivery")
	if delivery == "" {
		delivery = env.ID
	}
	if p.firstDelivery(delivery, now) {
		switch env.Event {
		case "plugin.disconnected":
			p.clear("plugin.disconnected")
		case "wakeup.confirmed":
			if c, ok := p.accept(env, now); ok {
				log.Printf("[RChat] wakeup confirmed by %s (confirmation %s, conversation %s): ACK", c.UserName, c.ID, c.ConversationID)
				if p.OnConfirmed != nil {
					p.OnConfirmed(c)
				}
			}
		}
	}
	w.WriteHeader(http.StatusOK)
}

// validSignature checks hex HMAC-SHA256(key, "{timestamp}.{body}") in constant
// time, inside the replay window.
func validSignature(key, sig, stamp string, body []byte, now time.Time) bool {
	ts, err := strconv.ParseInt(stamp, 10, 64)
	if err != nil || key == "" || sig == "" {
		return false
	}
	if d := now.Sub(time.Unix(ts, 0)); d > SignatureWindow || d < -SignatureWindow {
		return false
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(stamp + "."))
	mac.Write(body)
	return hmac.Equal([]byte(hex.EncodeToString(mac.Sum(nil))), []byte(sig))
}

// firstDelivery records the delivery id and reports whether it is new (RChat
// reuses the id on retries).
func (p *Plugin) firstDelivery(id string, now time.Time) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if _, dup := p.seen[id]; dup {
		return false
	}
	if len(p.seen) > maxSeen {
		for old, at := range p.seen {
			if now.Sub(at) > seenTTL {
				delete(p.seen, old)
			}
		}
	}
	p.seen[id] = now
	return true
}

// accept matches a wakeup.confirmed to a recent wakeup we sent and consumes it.
func (p *Plugin) accept(env webhookEnvelope, now time.Time) (Confirmation, bool) {
	if env.Data.Conversation == nil {
		return Confirmation{}, false
	}
	conv := env.Data.Conversation.ID
	p.mu.Lock()
	sentAt, ok := p.pending[conv]
	delete(p.pending, conv)
	p.mu.Unlock()
	if !ok || now.Sub(sentAt) > PendingTTL {
		log.Printf("[RChat] wakeup.confirmed for conversation %q ignored (no recent focus-helper wakeup)", conv)
		return Confirmation{}, false
	}
	return Confirmation{
		ID:             env.Data.Confirmation.ID,
		UserName:       env.Data.User.Name,
		ConversationID: conv,
		ConfirmedAt:    env.Data.Confirmation.ConfirmedAt,
	}, true
}
