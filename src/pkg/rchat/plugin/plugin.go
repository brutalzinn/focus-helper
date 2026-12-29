package plugin

import (
	"encoding/json"
	"io"
	"net/http"
	"sync"
	"time"
)

// Config comes from FOCUSHELPER_RCHAT_* (see FromEnv).
type Config struct {
	Domain       string // RChat login domain, e.g. chatme.rchat.tech
	ClientID     string
	ClientSecret string
	RedirectURI  string // https://<plugin origin>/oauth/callback
	WebhookURL   string // https://<plugin origin>/webhook
	StorePath    string // rchat-connection.json
	HTTPClient   *http.Client
}

// Plugin is the RChat agent plugin. OnConfirmed is called once per accepted
// wakeup.confirmed (focus-helper wires capacity AckCooldown to it).
type Plugin struct {
	cfg         Config
	OnConfirmed func(Confirmation)
	now         func() time.Time

	mu      sync.Mutex
	conn    *Connection
	pending map[string]time.Time
	seen    map[string]time.Time
	states  map[string]string
	jwks    *jwksStore
}

func New(cfg Config, conn *Connection) *Plugin {
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{Timeout: 10 * time.Second}
	}
	p := &Plugin{cfg: cfg, conn: conn, now: time.Now,
		pending: map[string]time.Time{}, seen: map[string]time.Time{}, states: map[string]string{}}
	if conn != nil {
		p.jwks = newJWKSStore(conn.URL, cfg.HTTPClient)
	}
	return p
}

func (p *Plugin) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/.well-known/rchat-plugin.json":
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(Manifest)
	case r.Method == http.MethodGet && r.URL.Path == "/connect":
		p.handleConnect(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/oauth/callback":
		p.handleCallback(w, r)
	case r.Method == http.MethodGet && r.URL.Path == "/webhook":
		_, _ = io.WriteString(w, "ok")
	case r.Method == http.MethodPost && r.URL.Path == "/webhook":
		p.handleWebhook(w, r)
	default:
		http.NotFound(w, r)
	}
}
