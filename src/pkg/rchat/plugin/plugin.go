package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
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
	case r.Method == http.MethodPost && r.URL.Path == "/api/auth/backchannel-logout":
		p.handleLogout(w, r)
	case r.Method == http.MethodPost && r.URL.Path == "/disconnect":
		p.handleDisconnect(w, r)
	default:
		http.NotFound(w, r)
	}
}

// handleLogout is RChat's OIDC back-channel logout. It is idempotent: with no
// connection there is nothing left to end.
func (p *Plugin) handleLogout(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if p.Connected() != nil {
		r.Body = http.MaxBytesReader(w, r.Body, maxWebhookBytes)
		if p.verifyLogoutToken(r.Context(), r.PostFormValue("logout_token")) == nil {
			http.Error(w, "invalid token", http.StatusBadRequest)
			return
		}
		p.clear("back-channel logout")
	}
	_, _ = io.WriteString(w, "ok")
}

// handleDisconnect revokes our token on RChat and forgets the connection. The
// proxy publishes the whole host, so only a local, unproxied client may call it.
func (p *Plugin) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	if !isLocal(r) {
		http.Error(w, "disconnect only from the focus-helper machine", http.StatusForbidden)
		return
	}
	if conn := p.Connected(); conn != nil {
		if err := p.revoke(r.Context(), conn); err != nil {
			log.Printf("[RChat] could not revoke the plugin token: %v", err)
		}
	}
	p.clear("disconnect")
	_, _ = io.WriteString(w, "disconnected")
}

func isLocal(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback() && r.Header.Get("X-Forwarded-For") == "" && r.Header.Get("X-Real-IP") == ""
}

func (p *Plugin) revoke(ctx context.Context, conn *Connection) error {
	// Without the agent's links, fall back to the documented path.
	agent, _ := p.agent(ctx, conn)
	form := url.Values{"token": {conn.Token}, "token_type_hint": {"access_token"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost,
		agent.link("revoke", conn.URL+"/api/oauth/revoke"), strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", acceptJSON)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(p.cfg.ClientID, p.cfg.ClientSecret)
	_, err = p.doRequest(req)
	return err
}

// Serve listens on addr with plain HTTP (the reverse proxy terminates TLS)
// until ctx is done.
func (p *Plugin) Serve(ctx context.Context, addr string) error {
	srv := &http.Server{Addr: addr, Handler: p, ReadHeaderTimeout: 10 * time.Second}
	stop := context.AfterFunc(ctx, func() {
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutdownCtx)
	})
	defer stop()
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("rchat plugin: %w", err)
	}
	return nil
}

// FromEnv reads FOCUSHELPER_RCHAT_*; ok is false (plugin off) without a client id.
func FromEnv() (Config, bool) {
	cfg := Config{
		Domain:       os.Getenv("FOCUSHELPER_RCHAT_DOMAIN"),
		ClientID:     os.Getenv("FOCUSHELPER_RCHAT_OAUTH_CLIENT_ID"),
		ClientSecret: os.Getenv("FOCUSHELPER_RCHAT_OAUTH_CLIENT_SECRET"),
		RedirectURI:  os.Getenv("FOCUSHELPER_RCHAT_OAUTH_REDIRECT_URI"),
		WebhookURL:   os.Getenv("FOCUSHELPER_RCHAT_WEBHOOK_URL"),
	}
	if cfg.ClientID == "" {
		return Config{}, false
	}
	dir, err := os.UserConfigDir()
	if err != nil {
		log.Printf("[RChat] plugin off: no user config dir: %v", err)
		return Config{}, false
	}
	cfg.StorePath = filepath.Join(dir, "focushelper", "rchat-connection.json")
	return cfg, true
}

// Addr is the plugin listen address, FOCUSHELPER_RCHAT_PLUGIN_ADDR.
func Addr() string {
	if addr := os.Getenv("FOCUSHELPER_RCHAT_PLUGIN_ADDR"); addr != "" {
		return addr
	}
	return "127.0.0.1:9600"
}
