package plugin

import (
	"encoding/json"
	"errors"
	"log"
	"net/url"
	"os"
	"path/filepath"
	"time"
)

// Connection is the persisted RChat plugin connection: the company URL plus the
// plugin agent's token and webhook signing key.
type Connection struct {
	URL        string `json:"url"`
	Token      string `json:"token"`
	SigningKey string `json:"signing_key"`
	AgentID    string `json:"agent_id"`
	AgentName  string `json:"agent_name"`
}

// LoadConnection reads the saved connection; nil, nil when there is none.
func LoadConnection(path string) (*Connection, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var c Connection
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, err
	}
	if c.URL == "" || c.Token == "" {
		return nil, nil
	}
	return &c, nil
}

// SaveConnection atomically writes the connection as 0600 JSON (it holds secrets).
func SaveConnection(path string, c *Connection) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// ClearConnection removes the saved connection; an absent file is not an error.
func ClearConnection(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

// Connected returns a copy of the current connection, or nil.
func (p *Plugin) Connected() *Connection {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conn == nil {
		return nil
	}
	c := *p.conn
	return &c
}

// clear drops the connection from memory and disk without calling RChat.
func (p *Plugin) clear(reason string) {
	p.mu.Lock()
	p.conn, p.jwks = nil, nil
	p.pending = map[string]time.Time{}
	p.mu.Unlock()
	_ = ClearConnection(p.cfg.StorePath)
	log.Printf("[RChat] plugin not connected (%s); reconnect at %s", reason, p.ConnectURL())
}

// ConnectURL is {redirect origin}/connect.
func (p *Plugin) ConnectURL() string {
	u, err := url.Parse(p.cfg.RedirectURI)
	if err != nil || u.Host == "" {
		return "/connect"
	}
	return u.Scheme + "://" + u.Host + "/connect"
}
