package capacity

import (
	"fmt"
	"sync"
	"time"
)

// AppState is the subset of state.AppState the Service needs. Declared here
// (not imported) so this package never depends on state, avoiding an import
// cycle (state stays capacity-agnostic).
type AppState struct {
	ResetAlertStateFn func()
}

// Service is the single core implementation shared by every adapter
// (HTTP, MCP/function-call, and internal callers like the activity monitor).
type Service struct {
	mu       sync.Mutex
	app      *AppState
	store    *Store
	notifier *Notifier
	window   *Window

	mode     ModeState
	cooldown CooldownState
}

// NewService builds a Service. app may be nil in tests that only exercise
// mode/window/cooldown logic without a real AppState.
func NewService(app *AppState, store *Store, notifier *Notifier, windowSize time.Duration) *Service {
	s := &Service{
		app:      app,
		store:    store,
		notifier: notifier,
		window:   NewWindow(windowSize),
	}
	if store != nil {
		s.mode = store.Load()
	} else {
		s.mode = ModeState{Mode: ModeNormal}
	}
	return s
}

// GetStatus returns the current mode, cooldown, and window snapshot.
func (s *Service) GetStatus() StatusView {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.expireModeLocked(now)
	return StatusView{
		Mode:     s.mode,
		Cooldown: s.cooldown,
		Window:   s.window.Evaluate(now),
	}
}

// ResetWindow discards recorded context events, e.g. when the user returns
// from idle and a fresh focus session starts.
func (s *Service) ResetWindow() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.window.Reset()
}

// expireModeLocked reverts an expired TTL mode back to normal. Caller holds mu.
func (s *Service) expireModeLocked(now time.Time) {
	if s.mode.ExpiresAt != nil && !now.Before(*s.mode.ExpiresAt) {
		s.mode = ModeState{Mode: ModeNormal, SetAt: now}
		if s.store != nil {
			_ = s.store.Save(s.mode)
		}
	}
}

// SetCapacityMode changes the daily capacity mode, persists it, and fires the
// crisis notifier on a transition into crisis.
func (s *Service) SetCapacityMode(mode Mode, reason string, ttl *time.Duration) (ModeState, error) {
	if !mode.valid() {
		return ModeState{}, fmt.Errorf("capacity: invalid mode %q", mode)
	}
	now := time.Now()
	var expires *time.Time
	if ttl != nil && *ttl > 0 {
		at := now.Add(*ttl)
		expires = &at
	}

	s.mu.Lock()
	wasCrisis := s.mode.Mode == ModeCrisis
	s.mode = ModeState{Mode: mode, Reason: reason, SetAt: now, ExpiresAt: expires}
	result := s.mode
	s.mu.Unlock()

	if s.store != nil {
		if err := s.store.Save(result); err != nil {
			return result, err
		}
	}
	if mode == ModeCrisis && !wasCrisis {
		s.notifier.NotifyCrisis(reason, now)
	}
	return result, nil
}

// AckCooldown clears alert/repeat state immediately, regardless of how long
// the quiet window has run, and records who acknowledged it.
func (s *Service) AckCooldown(source, note string) CooldownState {
	now := time.Now()
	s.mu.Lock()
	s.cooldown.QuietSince = &now
	s.cooldown.Acked = true
	s.cooldown.AckedAt = &now
	s.cooldown.AckSource = source
	result := s.cooldown
	s.mu.Unlock()

	if s.app != nil && s.app.ResetAlertStateFn != nil {
		s.app.ResetAlertStateFn()
	}
	_ = note // reserved for future audit logging
	return result
}

// RecordContextEvent records a human/passive ping under a repo/task key and
// returns the resulting window evaluation.
func (s *Service) RecordContextEvent(key, tier string, at time.Time) Evaluation {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.window.Record(ContextEvent{Key: key, Tier: tier, At: at})
	s.cooldown.LastEventAt = at
	s.cooldown.QuietSince = nil
	s.cooldown.Acked = false
	return s.window.Evaluate(at)
}

// EvaluateWindow checks for a true quiet window (no human/passive events for
// CapacityCooldownQuiet) and resets alert state once, then returns the
// current window evaluation.
func (s *Service) EvaluateWindow(now time.Time, quiet time.Duration) Evaluation {
	s.mu.Lock()
	s.expireModeLocked(now)
	lastEvent := s.cooldown.LastEventAt
	alreadyQuiet := s.cooldown.QuietSince != nil
	shouldReset := false
	if !lastEvent.IsZero() && !alreadyQuiet && now.Sub(lastEvent) >= quiet {
		s.cooldown.QuietSince = &now
		shouldReset = true
	}
	eval := s.window.Evaluate(now)
	s.mu.Unlock()

	if shouldReset && s.app != nil && s.app.ResetAlertStateFn != nil {
		s.app.ResetAlertStateFn()
	}
	return eval
}
