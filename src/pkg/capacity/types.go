package capacity

import "time"

// Mode is the user's declared daily capacity level.
type Mode string

const (
	ModeNormal  Mode = "normal"
	ModeReduced Mode = "reduced"
	ModeCrisis  Mode = "crisis"
)

func (m Mode) valid() bool {
	switch m {
	case ModeNormal, ModeReduced, ModeCrisis:
		return true
	default:
		return false
	}
}

// ModeState is the persisted capacity-mode record.
type ModeState struct {
	Mode      Mode       `json:"mode"`
	Reason    string     `json:"reason,omitempty"`
	SetAt     time.Time  `json:"set_at"`
	ExpiresAt *time.Time `json:"expires_at,omitempty"`
}

// CooldownState reports the quiet-window/acknowledgement state.
type CooldownState struct {
	LastEventAt time.Time  `json:"last_event_at"`
	QuietSince  *time.Time `json:"quiet_since,omitempty"`
	Acked       bool       `json:"acked"`
	AckedAt     *time.Time `json:"acked_at,omitempty"`
	AckSource   string     `json:"ack_source,omitempty"`
}

// StatusView is the single response shape returned by every adapter.
type StatusView struct {
	Mode     ModeState     `json:"mode"`
	Cooldown CooldownState `json:"cooldown"`
	Window   Evaluation    `json:"window"`
}

// ModeRequest is the decoded body of POST /v1/mode and set_capacity_mode.
type ModeRequest struct {
	Mode   Mode           `json:"mode"`
	Reason string         `json:"reason,omitempty"`
	TTL    *time.Duration `json:"ttl,omitempty"`
}

// CooldownAckRequest is the decoded body of POST /v1/cooldown/ack and
// ack_cooldown.
type CooldownAckRequest struct {
	Source string `json:"source,omitempty"`
	Note   string `json:"note,omitempty"`
}

// ContextEventRequest is the decoded body of POST /v1/events and
// record_context_event.
type ContextEventRequest struct {
	Key  string `json:"key"`
	Tier string `json:"tier"`
}
