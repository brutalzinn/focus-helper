package plugin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
)

// handleConnect sends the admin to RChat's login, remembering returnTo by state.
func (p *Plugin) handleConnect(w http.ResponseWriter, r *http.Request) {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	state := hex.EncodeToString(b)
	p.mu.Lock()
	p.states[state] = r.URL.Query().Get("returnTo")
	p.mu.Unlock()
	q := url.Values{"client_id": {p.cfg.ClientID}, "redirect_uri": {p.cfg.RedirectURI},
		"response_type": {"code"}, "scope": {"profile"}, "state": {state}}
	http.Redirect(w, r, "https://"+p.cfg.Domain+"/oauth/authorize?"+q.Encode(), http.StatusFound)
}

// handleCallback finishes the login and returns the admin to RChat.
func (p *Plugin) handleCallback(w http.ResponseWriter, r *http.Request) {
	code, state := r.URL.Query().Get("code"), r.URL.Query().Get("state")
	p.mu.Lock()
	returnTo, ok := p.states[state]
	delete(p.states, state)
	p.mu.Unlock()
	if code == "" || !ok {
		http.Error(w, "invalid or expired OAuth state, start again at /connect", http.StatusBadRequest)
		return
	}
	conn, err := p.connect(r.Context(), code)
	if err != nil {
		http.Error(w, "rchat connect failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	http.Redirect(w, r, safeReturnTo(returnTo, conn.URL), http.StatusFound)
}

// safeReturnTo keeps the redirect on the RChat origin (no open redirect).
func safeReturnTo(candidate, rchatURL string) string {
	base, _ := url.Parse(rchatURL)
	fallback := strings.TrimRight(rchatURL, "/") + "/company/settings"
	if candidate == "" || base == nil {
		return fallback
	}
	target, err := base.Parse(candidate)
	if err != nil || target.Scheme != base.Scheme || target.Host != base.Host {
		return fallback
	}
	return target.String()
}

// connect: token exchange -> userinfo -> plugin token -> agent -> signing key -> webhook -> save.
func (p *Plugin) connect(ctx context.Context, code string) (*Connection, error) {
	var tok struct {
		AccessToken string `json:"access_token"`
	}
	form := url.Values{"grant_type": {"authorization_code"}, "client_id": {p.cfg.ClientID},
		"client_secret": {p.cfg.ClientSecret}, "redirect_uri": {p.cfg.RedirectURI}, "code": {code}}
	if err := p.do(ctx, http.MethodPost, "https://"+p.cfg.Domain+"/oauth/token", "", form, nil, &tok); err != nil {
		return nil, fmt.Errorf("token exchange: %w", err)
	}
	var profile struct {
		Company struct {
			Domain string `json:"domain"`
		} `json:"company"`
	}
	if err := p.do(ctx, http.MethodGet, "https://"+p.cfg.Domain+"/api/oauth/userinfo", tok.AccessToken, nil, nil, &profile); err != nil {
		return nil, fmt.Errorf("userinfo: %w", err)
	}
	var creds struct {
		URL   string `json:"url"`
		Token string `json:"token"`
	}
	if err := p.do(ctx, http.MethodPost, "https://"+profile.Company.Domain+"/api/oauth/plugin/token", tok.AccessToken, nil, nil, &creds); err != nil {
		return nil, fmt.Errorf("plugin token: %w", err)
	}
	if creds.URL == "" || creds.Token == "" {
		return nil, errors.New("plugin token: RChat returned no url or token")
	}
	conn := &Connection{URL: strings.TrimRight(creds.URL, "/"), Token: creds.Token}
	agent, err := p.agent(ctx, conn)
	if err != nil {
		return nil, err
	}
	conn.AgentID, conn.AgentName = agent.Data.ID, agent.Data.Name
	conn.SigningKey, err = p.fetchSigningKey(ctx, conn, agent.link("signing_key", conn.URL+"/api/webhooks/signing-key"))
	if err != nil {
		return nil, err
	}
	if err := p.ensureWebhook(ctx, conn, agent.link("webhooks", conn.URL+"/api/webhooks")); err != nil {
		return nil, err
	}
	if err := SaveConnection(p.cfg.StorePath, conn); err != nil {
		return nil, err
	}
	p.mu.Lock()
	p.conn, p.jwks = conn, newJWKSStore(conn.URL, p.cfg.HTTPClient)
	p.mu.Unlock()
	log.Printf("[RChat] plugin connected as %s (%s) on %s", conn.AgentName, conn.AgentID, conn.URL)
	return conn, nil
}
