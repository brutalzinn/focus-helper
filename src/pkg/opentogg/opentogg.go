// Package opentogg integrates focus-helper with the OpenTogg time tracker API:
// it registers hyperfocus moments as tagged time entries and lists entries for
// the local web panel.
package opentogg

import (
	"bytes"
	"context"
	"crypto/sha1"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	defaultVectorName  = "Focus Helper"
	defaultVectorColor = "#6B7280"
	defaultTagName     = "Hiperfoco"
)

var ErrDisabled = errors.New("opentogg integration is not configured")

// ActivityMergeGap is how close two tracking slices for the same subject must
// be to coalesce into one OpenTogg time entry.
const ActivityMergeGap = 2 * time.Minute

type Config struct {
	BaseURL    string
	Token      string
	VectorName string
	TagName    string
}

// LoadConfig reads OpenTogg credentials from env variables or the local
// roadmap integration env file (~/.config/roadmap/integrations/opentogg.env).
func LoadConfig() Config {
	values := readEnvFile(envFilePath())
	pick := func(keys ...string) string {
		for _, key := range keys {
			if v := strings.TrimSpace(os.Getenv(key)); v != "" {
				return v
			}
			if v := strings.TrimSpace(values[key]); v != "" {
				return v
			}
		}
		return ""
	}
	cfg := Config{
		BaseURL:    normalizeBaseURL(pick("FOCUSHELPER_OPENTOGG_URL", "OPENTOGG_BASE_URL", "BASE_URL")),
		Token:      pick("FOCUSHELPER_OPENTOGG_TOKEN", "OPENTOGG_TOKEN", "TOKEN"),
		VectorName: pick("FOCUSHELPER_OPENTOGG_VECTOR", "OPENTOGG_VECTOR"),
		TagName:    pick("FOCUSHELPER_OPENTOGG_TAG", "OPENTOGG_TAG"),
	}
	if cfg.VectorName == "" {
		cfg.VectorName = defaultVectorName
	}
	if cfg.TagName == "" {
		cfg.TagName = defaultTagName
	}
	return cfg
}

// RequireConfig returns the OpenTogg configuration or an error when the
// integration is not configured. OpenTogg is the single source of truth for
// focus telemetry, so focus-helper refuses to start without it.
func RequireConfig() (Config, error) {
	cfg := LoadConfig()
	if !cfg.Enabled() {
		return cfg, errors.New("OpenTogg is required: configure FOCUSHELPER_OPENTOGG_URL and FOCUSHELPER_OPENTOGG_TOKEN or ~/.config/roadmap/integrations/opentogg.env")
	}
	return cfg, nil
}

func envFilePath() string {
	if path := os.Getenv("FOCUSHELPER_OPENTOGG_ENV"); path != "" {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".config", "roadmap", "integrations", "opentogg.env")
}

func readEnvFile(path string) map[string]string {
	out := map[string]string{}
	if path == "" {
		return out
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return out
	}
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 && ((value[0] == '\'' && value[len(value)-1] == '\'') || (value[0] == '"' && value[len(value)-1] == '"')) {
			value = value[1 : len(value)-1]
		}
		out[key] = value
	}
	return out
}

func normalizeBaseURL(raw string) string {
	raw = strings.TrimRight(strings.TrimSpace(raw), "/")
	if raw == "" {
		return ""
	}
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	if !strings.HasPrefix(strings.TrimRight(u.Path, "/"), "/api/") {
		u.Path = strings.TrimRight(u.Path, "/") + "/api/v1"
	}
	return strings.TrimRight(u.String(), "/")
}

func (c Config) Enabled() bool { return c.BaseURL != "" && c.Token != "" }

type Vector struct {
	ExternalID string `json:"external_id"`
	Name       string `json:"name"`
	Color      string `json:"color"`
}

type Tag struct {
	ExternalID string `json:"external_id"`
	Name       string `json:"name"`
}

type TimeEntry struct {
	ID          int64      `json:"id"`
	ExternalID  string     `json:"external_id"`
	Description string     `json:"description"`
	StartedAt   time.Time  `json:"started_at"`
	StoppedAt   *time.Time `json:"stopped_at"`
	Vector      *Vector    `json:"vector"`
	Tags        []Tag      `json:"tags"`
}

type Moment struct {
	ID          string
	Description string
	Subject     string
	Level       string
	StartedAt   time.Time
	EndedAt     time.Time
	Tags        []string // tag names, e.g. "Hiperfoco", "Working"
}

const (
	TagHiperfoco = "Hiperfoco"
	TagWorking   = "Working"
	TagRelax     = "Relax"
)

type Client struct {
	cfg         Config
	http        *http.Client
	mu          sync.Mutex
	vectorID    string
	vectorColor string
	tagIDs      map[string]string
	windows     map[string]string // hyperfocus window key -> OpenTogg entry external_id

	activityMu      sync.Mutex
	trackingLoaded  bool
	tracking        *trackingState
	activityEntries map[string]string // Moment.ID -> OpenTogg external_id, so a continuing session always PATCHes instead of re-POSTing
}

type trackingState struct {
	externalID string
	subject    string
	start      time.Time
	end        time.Time
	tags       []string
}

func isZeroDurationGeneralUse(m Moment) bool {
	if m.EndedAt.After(m.StartedAt) {
		return false
	}
	subject := strings.TrimSpace(m.Subject)
	return subject == "" || strings.EqualFold(subject, "General Use")
}

func NewClient(cfg Config) *Client {
	return &Client{
		cfg:             cfg,
		http:            &http.Client{Timeout: 10 * time.Second},
		tagIDs:          make(map[string]string),
		windows:         make(map[string]string),
		activityEntries: make(map[string]string),
	}
}

func (c *Client) Enabled() bool { return c.cfg.Enabled() }

// EpisodeID returns a deterministic UUID for one continuous focus episode, so
// repeated alert moments update the same OpenTogg entry.
func EpisodeID(start time.Time) string {
	return deterministicID("focus-helper-hyperfocus:" + start.UTC().Format(time.RFC3339Nano))
}

// ActivityID returns a deterministic UUID for one activity span.
func ActivityID(start time.Time, subject string) string {
	return deterministicID("focus-helper-activity:" + start.UTC().Format(time.RFC3339Nano) + ":" + subject)
}

func deterministicID(seed string) string {
	sum := sha1.Sum([]byte(seed))
	b := sum[:16]
	b[6] = (b[6] & 0x0f) | 0x50
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%08x-%04x-%04x-%04x-%012x",
		b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

func (c *Client) RegisterMoment(ctx context.Context, m Moment) error {
	return c.importMoment(ctx, m)
}

// CurrentTimer returns the running OpenTogg time entry, or nil when no timer
// is active.
func (c *Client) CurrentTimer(ctx context.Context) (*TimeEntry, error) {
	if !c.Enabled() {
		return nil, ErrDisabled
	}
	var resp struct {
		Running bool       `json:"running"`
		Data    *TimeEntry `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/time-entries/current", nil, &resp); err != nil {
		return nil, err
	}
	if !resp.Running || resp.Data == nil {
		return nil, nil
	}
	return resp.Data, nil
}

// StartTimer starts a new OpenTogg timer. OpenTogg stops any currently
// running timer when a new one is created.
func (c *Client) StartTimer(ctx context.Context, description string, tags []string) (*TimeEntry, error) {
	if !c.Enabled() {
		return nil, ErrDisabled
	}
	vectorID, _, ensured, err := c.ensureClassification(ctx, tags)
	if err != nil {
		return nil, err
	}
	var created struct {
		Data TimeEntry `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/time-entries", map[string]any{
		"description": description,
		"vector_id":   vectorID,
	}, &created); err != nil {
		return nil, err
	}
	if created.Data.ExternalID == "" {
		return nil, errors.New("opentogg start timer: empty external_id")
	}
	if len(ensured) == 0 {
		return &created.Data, nil
	}
	tagIDs := make([]string, 0, len(ensured))
	for _, tag := range ensured {
		tagIDs = append(tagIDs, tag.externalID)
	}
	// The start endpoint only accepts description/vector, so attach tags with a
	// follow-up update. stopped_at is intentionally omitted to keep the timer
	// running.
	var updated struct {
		Data TimeEntry `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodPut, "/time-entries/"+created.Data.ExternalID, map[string]any{
		"description": description,
		"vector_id":   vectorID,
		"tag_ids":     tagIDs,
	}, &updated); err != nil {
		// The timer is already running; missing tags should not turn a started
		// timer into an error in the panel.
		log.Printf("OpenTogg timer tag update failed for %s: %v", created.Data.ExternalID, err)
		return &created.Data, nil
	}
	if updated.Data.ExternalID != "" {
		return &updated.Data, nil
	}
	return &created.Data, nil
}

// StopTimer stops the currently running OpenTogg timer.
func (c *Client) StopTimer(ctx context.Context) error {
	if !c.Enabled() {
		return ErrDisabled
	}
	return c.doJSON(ctx, http.MethodPatch, "/time-entries/current/stop", nil, nil)
}

func (c *Client) normalizeMoment(m Moment) Moment {
	if m.Level == "" {
		m.Level = "hyperfocus"
	}
	if m.StartedAt.IsZero() {
		m.StartedAt = time.Now()
	}
	if m.EndedAt.IsZero() || m.EndedAt.Before(m.StartedAt) {
		m.EndedAt = m.StartedAt
	}
	if m.ID == "" {
		m.ID = EpisodeID(m.StartedAt)
	}
	if strings.TrimSpace(m.Description) == "" {
		dur := m.EndedAt.Sub(m.StartedAt).Round(time.Second)
		subject := m.Subject
		if subject == "" {
			subject = "General Use"
		}
		m.Description = fmt.Sprintf("Focus (%s) · %s · %s", m.Level, subject, dur)
	}
	if m.Tags == nil {
		m.Tags = []string{c.cfg.TagName}
	}
	return m
}

func (c *Client) importMoment(ctx context.Context, m Moment) error {
	if !c.Enabled() {
		return ErrDisabled
	}
	m = c.normalizeMoment(m)
	if isZeroDurationGeneralUse(m) {
		return nil
	}
	vectorID, vectorColor, tags, err := c.ensureClassification(ctx, m.Tags)
	if err != nil {
		return err
	}
	tagPayload := make([]map[string]any, 0, len(tags))
	tagIDs := make([]string, 0, len(tags))
	for _, tag := range tags {
		tagPayload = append(tagPayload, map[string]any{
			"external_id": tag.externalID,
			"name":        tag.name,
		})
		tagIDs = append(tagIDs, tag.externalID)
	}
	payload := map[string]any{
		"version": 1,
		"vectors": []map[string]any{{
			"external_id": vectorID,
			"name":        c.cfg.VectorName,
			"color":       vectorColor,
		}},
		"tags": tagPayload,
		"time_entries": []map[string]any{{
			"external_id":        m.ID,
			"description":        m.Description,
			"vector_external_id": vectorID,
			"tag_external_ids":   tagIDs,
			"started_at":         m.StartedAt.UTC().Format(time.RFC3339),
			"stopped_at":         m.EndedAt.UTC().Format(time.RFC3339),
		}},
	}
	return c.doJSON(ctx, http.MethodPost, "/import", payload, nil)
}

// FormatTrackingDescription renders the description used for tracked activity
// time entries. It is shared by the monitor and by merged OpenTogg updates.
// Duration and tags are kept out of the text (duration lives in started_at/
// stopped_at, tags live in OpenTogg's own tags field) so the description stays
// stable across updates and reports can group by it.
func FormatTrackingDescription(subject string) string {
	return "Tracking: " + subject
}

func trackingSubject(description string) string {
	const prefix = "Tracking: "
	if !strings.HasPrefix(description, prefix) {
		return ""
	}
	rest := strings.TrimPrefix(description, prefix)
	if i := strings.Index(rest, " · "); i >= 0 {
		return strings.TrimSpace(rest[:i])
	}
	return strings.TrimSpace(rest)
}

func unionTags(a, b []string) []string {
	out := make([]string, 0, len(a)+len(b))
	seen := make(map[string]bool, len(a)+len(b))
	for _, list := range [][]string{a, b} {
		for _, raw := range list {
			name := strings.TrimSpace(raw)
			if name == "" {
				continue
			}
			key := strings.ToLower(name)
			if seen[key] {
				continue
			}
			seen[key] = true
			out = append(out, name)
		}
	}
	return out
}

func (c *Client) loadLatestTracking(ctx context.Context) (*trackingState, error) {
	entries, err := c.ListFocusTimeEntries(ctx)
	if err != nil {
		return nil, err
	}
	var best *TimeEntry
	for i := range entries {
		e := &entries[i]
		if trackingSubject(e.Description) == "" {
			continue
		}
		if best == nil || e.StartedAt.After(best.StartedAt) || (e.StartedAt.Equal(best.StartedAt) && e.ID > best.ID) {
			best = e
		}
	}
	if best == nil {
		return nil, nil
	}
	end := best.StartedAt
	if best.StoppedAt != nil {
		end = *best.StoppedAt
	}
	tags := make([]string, 0, len(best.Tags))
	for _, tag := range best.Tags {
		tags = append(tags, tag.Name)
	}
	return &trackingState{
		externalID: best.ExternalID,
		subject:    trackingSubject(best.Description),
		start:      best.StartedAt,
		end:        end,
		tags:       tags,
	}, nil
}

func (c *Client) mergeTracking(m Moment) (trackingState, Moment) {
	prev := *c.tracking
	start := prev.start
	if m.StartedAt.Before(start) {
		start = m.StartedAt
	}
	end := prev.end
	if m.EndedAt.After(end) {
		end = m.EndedAt
	}
	tags := unionTags(prev.tags, m.Tags)
	desc := m.Description
	if strings.HasPrefix(desc, "Tracking: ") || desc == "" {
		desc = FormatTrackingDescription(m.Subject)
	}
	mergedMoment := m
	mergedMoment.StartedAt = start
	mergedMoment.EndedAt = end
	mergedMoment.Tags = tags
	mergedMoment.Description = desc
	state := trackingState{
		externalID: prev.externalID,
		subject:    prev.subject,
		start:      start,
		end:        end,
		tags:       tags,
	}
	return state, mergedMoment
}

// RegisterActivityMoment writes a tracked activity span to OpenTogg. Consecutive
// slices for the same subject separated by at most ActivityMergeGap are folded
// into the existing OpenTogg entry instead of creating noisy short entries.
func (c *Client) RegisterActivityMoment(ctx context.Context, m Moment) error {
	if !c.Enabled() {
		return ErrDisabled
	}
	m = c.normalizeMoment(m)
	if isZeroDurationGeneralUse(m) {
		return nil
	}
	c.activityMu.Lock()
	defer c.activityMu.Unlock()

	// A continuing session (same Moment.ID, sent again every tick while the
	// subject stays active) always PATCHes the entry it already created,
	// regardless of how long the session has run. Falling back to the
	// time-gap merge heuristic below for every tick is what caused a brand
	// new OpenTogg entry every ~2 minutes for one long session.
	if externalID, ok := c.activityEntries[m.ID]; ok {
		if err := c.updateEntry(ctx, externalID, m); err != nil {
			return err
		}
		c.setTracking(externalID, m)
		return nil
	}

	if !c.trackingLoaded {
		latest, err := c.loadLatestTracking(ctx)
		if err != nil {
			return err
		}
		c.tracking = latest
		c.trackingLoaded = true
	}
	if c.tracking != nil && strings.EqualFold(c.tracking.subject, m.Subject) {
		gap := m.StartedAt.Sub(c.tracking.end)
		if gap >= -ActivityMergeGap && gap <= ActivityMergeGap {
			if !m.EndedAt.After(c.tracking.end) {
				return nil // already covered by the existing entry
			}
			state, merged := c.mergeTracking(m)
			if err := c.updateEntry(ctx, state.externalID, merged); err == nil {
				c.tracking = &state
				c.activityEntries[m.ID] = state.externalID
				return nil
			}
		}
	}
	if err := c.importMoment(ctx, m); err != nil {
		return err
	}
	externalID, err := c.findLatestEntry(ctx, m.Description, m.StartedAt)
	if err != nil {
		return err
	}
	c.setTracking(externalID, m)
	c.activityEntries[m.ID] = externalID
	return nil
}

// setTracking records the OpenTogg entry an in-progress activity session maps
// to, so the next tick for the same session knows which entry to PATCH.
func (c *Client) setTracking(externalID string, m Moment) {
	c.tracking = &trackingState{
		externalID: externalID,
		subject:    m.Subject,
		start:      m.StartedAt,
		end:        m.EndedAt,
		tags:       append([]string{}, m.Tags...),
	}
}

// ForgetActivity drops the cached external_id for a finished session so the
// map does not grow without bound across a long-running daemon.
func (c *Client) ForgetActivity(id string) {
	c.activityMu.Lock()
	delete(c.activityEntries, id)
	c.activityMu.Unlock()
}

// RegisterHyperfocusWindow creates or updates one OpenTogg entry for a
// hyperfocus window. OpenTogg assigns its own external id on import, so the
// entry is located once after creation and updated by that id afterwards.
func (c *Client) RegisterHyperfocusWindow(ctx context.Context, key string, m Moment) error {
	if !c.Enabled() {
		return ErrDisabled
	}
	m.ID = key
	m = c.normalizeMoment(m)
	if isZeroDurationGeneralUse(m) {
		return nil
	}
	c.mu.Lock()
	externalID := c.windows[key]
	c.mu.Unlock()
	if externalID != "" {
		if err := c.updateEntry(ctx, externalID, m); err == nil {
			return nil
		}
		// If the remote entry disappeared, recreate it below.
	}
	if err := c.importMoment(ctx, m); err != nil {
		return err
	}
	located, err := c.findLatestEntry(ctx, m.Description, m.StartedAt)
	if err != nil {
		return err
	}
	c.mu.Lock()
	if c.windows == nil {
		c.windows = make(map[string]string)
	}
	c.windows[key] = located
	c.mu.Unlock()
	return nil
}

func (c *Client) findLatestEntry(ctx context.Context, description string, startedAt time.Time) (string, error) {
	var resp struct {
		Data []TimeEntry `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/time-entries?per_page=100&page=1", nil, &resp); err != nil {
		return "", err
	}
	wantStart := startedAt.UTC().Truncate(time.Second)
	var best *TimeEntry
	for i := range resp.Data {
		e := &resp.Data[i]
		if e.Description != description {
			continue
		}
		if !e.StartedAt.UTC().Truncate(time.Second).Equal(wantStart) {
			continue
		}
		if best == nil || e.ID > best.ID {
			best = e
		}
	}
	if best == nil {
		return "", errors.New("created entry not found in OpenTogg list")
	}
	return best.ExternalID, nil
}

func (c *Client) updateEntry(ctx context.Context, externalID string, m Moment) error {
	vectorID, _, tags, err := c.ensureClassification(ctx, m.Tags)
	if err != nil {
		return err
	}
	tagIDs := make([]string, 0, len(tags))
	for _, tag := range tags {
		tagIDs = append(tagIDs, tag.externalID)
	}
	payload := map[string]any{
		"description": m.Description,
		"vector_id":   vectorID,
		"tag_ids":     tagIDs,
		"started_at":  m.StartedAt.UTC().Format(time.RFC3339),
		"stopped_at":  m.EndedAt.UTC().Format(time.RFC3339),
	}
	return c.doJSON(ctx, http.MethodPut, "/time-entries/"+externalID, payload, nil)
}

type ensuredTag struct {
	name       string
	externalID string
}

func (c *Client) ensureClassification(ctx context.Context, tagNames []string) (vectorID, vectorColor string, tags []ensuredTag, err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.vectorID == "" {
		if c.vectorID, c.vectorColor, err = c.ensureVector(ctx); err != nil {
			return "", "", nil, err
		}
	}
	seen := make(map[string]bool)
	for _, raw := range tagNames {
		name := strings.TrimSpace(raw)
		if name == "" {
			continue
		}
		key := strings.ToLower(name)
		if seen[key] {
			continue
		}
		seen[key] = true
		id := c.tagIDs[key]
		if id == "" {
			id, err = c.ensureTag(ctx, name)
			if err != nil {
				return "", "", nil, err
			}
			c.tagIDs[key] = id
		}
		tags = append(tags, ensuredTag{name: name, externalID: id})
	}
	return c.vectorID, c.vectorColor, tags, nil
}

func (c *Client) ensureVector(ctx context.Context) (string, string, error) {
	var list struct {
		Data []Vector `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/vectors", nil, &list); err != nil {
		return "", "", fmt.Errorf("list vectors: %w", err)
	}
	for _, v := range list.Data {
		if strings.EqualFold(strings.TrimSpace(v.Name), c.cfg.VectorName) {
			color := v.Color
			if color == "" {
				color = defaultVectorColor
			}
			return v.ExternalID, color, nil
		}
	}
	var created struct {
		Data Vector `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/vectors", map[string]any{
		"name": c.cfg.VectorName, "color": defaultVectorColor,
	}, &created); err != nil {
		return "", "", fmt.Errorf("create vector: %w", err)
	}
	if created.Data.ExternalID == "" {
		return "", "", errors.New("create vector: empty external_id")
	}
	color := created.Data.Color
	if color == "" {
		color = defaultVectorColor
	}
	return created.Data.ExternalID, color, nil
}

func (c *Client) ensureTag(ctx context.Context, name string) (string, error) {
	var list struct {
		Data []Tag `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/tags", nil, &list); err != nil {
		return "", fmt.Errorf("list tags: %w", err)
	}
	for _, t := range list.Data {
		if strings.EqualFold(strings.TrimSpace(t.Name), name) {
			return t.ExternalID, nil
		}
	}
	var created struct {
		Data Tag `json:"data"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/tags", map[string]any{"name": name}, &created); err != nil {
		return "", fmt.Errorf("create tag %q: %w", name, err)
	}
	if created.Data.ExternalID == "" {
		return "", fmt.Errorf("create tag %q: empty external_id", name)
	}
	return created.Data.ExternalID, nil
}

// ListFocusTimeEntries returns OpenTogg time entries in focus-helper's vector.
func (c *Client) ListFocusTimeEntries(ctx context.Context) ([]TimeEntry, error) {
	entries, err := c.ListTimeEntries(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]TimeEntry, 0, len(entries))
	for _, e := range entries {
		if e.Vector != nil && c.cfg.VectorName != "" && !strings.EqualFold(e.Vector.Name, c.cfg.VectorName) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// ListTimeEntries returns all pages of OpenTogg time entries, newest first.
func (c *Client) ListTimeEntries(ctx context.Context) ([]TimeEntry, error) {
	if !c.Enabled() {
		return nil, ErrDisabled
	}
	var all []TimeEntry
	const perPage = 100
	for page := 1; page <= 100; page++ {
		var resp struct {
			Data        []TimeEntry `json:"data"`
			CurrentPage int         `json:"current_page"`
			LastPage    int         `json:"last_page"`
		}
		path := fmt.Sprintf("/time-entries?per_page=%d&page=%d", perPage, page)
		if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
			return nil, err
		}
		all = append(all, resp.Data...)
		if resp.LastPage <= page || len(resp.Data) == 0 {
			break
		}
	}
	if all == nil {
		all = []TimeEntry{}
	}
	return all, nil
}

func (c *Client) doJSON(ctx context.Context, method, path string, body any, out any) error {
	var reader io.Reader
	if body != nil {
		data, err := json.Marshal(body)
		if err != nil {
			return err
		}
		reader = bytes.NewReader(data)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.cfg.BaseURL+path, reader)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.cfg.Token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("opentogg %s %s: %s: %s", method, path, resp.Status, strings.TrimSpace(string(data)))
	}
	if out != nil && len(bytes.TrimSpace(data)) > 0 {
		if err := json.Unmarshal(data, out); err != nil {
			return fmt.Errorf("decode opentogg response: %w", err)
		}
	}
	return nil
}

var (
	defaultMu     sync.Mutex
	defaultClient *Client
)

// DefaultClient returns the process-wide OpenTogg client. Configuration is
// re-read so tests and environment changes never stay stuck on a disabled
// client; if the configuration changed, a fresh client is created.
func DefaultClient() *Client {
	cfg := LoadConfig()
	defaultMu.Lock()
	defer defaultMu.Unlock()
	if defaultClient == nil || defaultClient.cfg != cfg {
		defaultClient = NewClient(cfg)
	}
	return defaultClient
}

// ResetDefaultClient clears the cached default client (used by tests).
func ResetDefaultClient() {
	defaultMu.Lock()
	defaultClient = nil
	defaultMu.Unlock()
}

type windowUpdate struct {
	client  *Client
	key     string
	start   time.Time
	end     time.Time
	subject string
	level   string
	tags    []string
}

var (
	windowQueue     = make(chan windowUpdate, 64)
	windowWorkerOne sync.Once
)

// RegisterHyperfocusWindowAsync queues a hyperfocus window create/update on a
// single worker so start, level changes, and final end are applied in order.
func RegisterHyperfocusWindowAsync(key string, start, end time.Time, subject, level string, tags []string) {
	client := DefaultClient()
	if !client.Enabled() {
		return
	}
	windowWorkerOne.Do(func() { go windowWorker() })
	select {
	case windowQueue <- windowUpdate{client: client, key: key, start: start, end: end, subject: subject, level: level, tags: tags}:
	default:
		log.Printf("OpenTogg hyperfocus window queue full, dropping update for %s", key)
	}
}

func windowWorker() {
	for u := range windowQueue {
		client := u.client
		if client == nil {
			client = DefaultClient()
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		m := Moment{
			ID:          u.key,
			Description: fmt.Sprintf("Hyperfocus (%s) · %s · %s", u.level, u.subject, u.end.Sub(u.start).Round(time.Second)),
			Subject:     u.subject,
			Level:       u.level,
			StartedAt:   u.start,
			EndedAt:     u.end,
			Tags:        u.tags,
		}
		err := client.RegisterHyperfocusWindow(ctx, u.key, m)
		cancel()
		if err != nil {
			log.Printf("OpenTogg hyperfocus window failed: %v", err)
			continue
		}
		log.Printf("OpenTogg hyperfocus window registered: %s", m.Description)
	}
}

type activityQueueEvent struct {
	client   *Client
	moment   *Moment
	forgetID string
}

var (
	activityQueue     = make(chan activityQueueEvent, 128)
	activityWorkerOne sync.Once
)

func ensureActivityWorker() {
	activityWorkerOne.Do(func() { go activityWorker() })
}

func activityWorker() {
	for ev := range activityQueue {
		client := ev.client
		if client == nil {
			client = DefaultClient()
		}
		if ev.forgetID != "" {
			client.ForgetActivity(ev.forgetID)
			continue
		}
		if ev.moment == nil || !client.Enabled() {
			continue
		}
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		err := client.RegisterActivityMoment(ctx, *ev.moment)
		cancel()
		if err != nil {
			log.Printf("OpenTogg activity entry failed: %v", err)
			continue
		}
		log.Printf("OpenTogg entry registered: %s", ev.moment.Description)
	}
}

// RegisterAsync queues a tracked activity span on a single background worker.
// Ordered processing keeps one continuing session on one entry (first POST,
// then PUT updates) and never blocks core monitoring when OpenTogg is offline
// or disabled.
func RegisterAsync(m Moment) {
	client := DefaultClient()
	if !client.Enabled() {
		return
	}
	ensureActivityWorker()
	select {
	case activityQueue <- activityQueueEvent{client: client, moment: &m}:
	default:
		log.Printf("OpenTogg activity queue full, dropping update for %s", m.ID)
	}
}

// ForgetActivityAsync queues removal of a finished session's cached external
// id after any pending final update has been processed.
func ForgetActivityAsync(id string) {
	if id == "" {
		return
	}
	client := DefaultClient()
	if !client.Enabled() {
		return
	}
	ensureActivityWorker()
	select {
	case activityQueue <- activityQueueEvent{client: client, forgetID: id}:
	default:
		client.ForgetActivity(id)
	}
}

// AccumulatedFocusDuration reconstructs the continuous focus time from OpenTogg
// tracking entries. Only recent tracking slices ending within idleTimeout of now
// count; earlier slices belong to a finished focus session.
func AccumulatedFocusDuration(entries []TimeEntry, now time.Time, idleTimeout time.Duration) time.Duration {
	type span struct{ start, end time.Time }
	spans := make([]span, 0, len(entries))
	for _, e := range entries {
		if !strings.HasPrefix(e.Description, "Tracking: ") {
			continue
		}
		end := e.StartedAt
		if e.StoppedAt != nil {
			end = *e.StoppedAt
		}
		if end.After(now) {
			end = now
		}
		if !end.After(e.StartedAt) {
			continue
		}
		spans = append(spans, span{start: e.StartedAt, end: end})
	}
	if len(spans) == 0 {
		return 0
	}
	sort.Slice(spans, func(i, j int) bool { return spans[i].start.Before(spans[j].start) })
	merged := make([]span, 0, len(spans))
	for _, s := range spans {
		if len(merged) > 0 && !s.start.After(merged[len(merged)-1].end) {
			if s.end.After(merged[len(merged)-1].end) {
				merged[len(merged)-1].end = s.end
			}
			continue
		}
		merged = append(merged, s)
	}
	if idleTimeout < 0 {
		idleTimeout = 0
	}
	if now.Sub(merged[len(merged)-1].end) > idleTimeout {
		return 0
	}
	var total time.Duration
	for i := len(merged) - 1; i >= 0; i-- {
		total += merged[i].end.Sub(merged[i].start)
		if i > 0 && merged[i].start.Sub(merged[i-1].end) > idleTimeout {
			break
		}
	}
	return total
}

// CurrentFocusDuration reads Focus Helper entries from OpenTogg and returns the
// focus time that survives a daemon restart.
func (c *Client) CurrentFocusDuration(ctx context.Context, now time.Time, idleTimeout time.Duration) (time.Duration, error) {
	entries, err := c.ListFocusTimeEntries(ctx)
	if err != nil {
		return 0, err
	}
	return AccumulatedFocusDuration(entries, now, idleTimeout), nil
}
