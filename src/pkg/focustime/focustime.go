// Package focustime implements focus-helper's built-in plain-text time
// tracker. It is the default tracking sink and works with no plugins,
// network, or external service.
//
// Each line of the file is one tracked interval:
//
//	<start RFC3339> <end RFC3339> <subject> <#Tag>
//
// While an interval is active its end timestamp is updated in place (the file
// is rewritten atomically), so regular activity-check ticks never append
// duplicate rows. Subject/tag transitions and idle/shutdown finalization close
// the previous interval and start a new line.
package focustime

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	TagRelax      = "#Relax"
	TagWorking    = "#Working"
	TagHiperfoco  = "#Hiperfoco"
	defaultName   = "General Use"
	focusFileName = "focus-time.txt"
)

// Record is one tracked interval.
type Record struct {
	Start   time.Time
	End     time.Time
	Subject string
	Tag     string
}

// PathForConfig resolves the plain-text focus-time file path. Explicit
// configured paths win, then environment overrides, then the XDG state
// directory, then ~/.local/state/focushelper/focus-time.txt.
func PathForConfig(configured string) string {
	configured = strings.TrimSpace(configured)
	if configured == "" {
		for _, key := range []string{
			"FOCUSHELPER_FOCUS_TIME_FILE",
			"FOCUSHELPER_TIME_TRACKING_FILE",
			"FOCUSHELPER_TIME_FILE",
		} {
			if v := strings.TrimSpace(os.Getenv(key)); v != "" {
				configured = v
				break
			}
		}
	}
	if configured == "" {
		configured = DefaultPath()
	}
	if configured == "~" || strings.HasPrefix(configured, "~/") || strings.HasPrefix(configured, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			configured = filepath.Join(home, strings.TrimLeft(configured[1:], `/\`))
		}
	}
	return configured
}

// DefaultPath returns ~/.local/state/focushelper/focus-time.txt (or the same
// under XDG_STATE_HOME).
func DefaultPath() string {
	if state := strings.TrimSpace(os.Getenv("XDG_STATE_HOME")); state != "" {
		return filepath.Join(state, "focushelper", focusFileName)
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return focusFileName
	}
	return filepath.Join(home, ".local", "state", "focushelper", focusFileName)
}

// Tracker owns one focus-time text file. Methods are safe for concurrent use.
type Tracker struct {
	mu          sync.Mutex
	path        string
	records     []Record
	activeIndex int
}

// Open loads an existing focus-time file (preserving its records) and returns
// a tracker ready to append/update intervals. A missing file is not an error.
func Open(path string) (*Tracker, error) {
	if strings.TrimSpace(path) == "" {
		return nil, errors.New("focus time file path is empty")
	}
	t := &Tracker{path: path, activeIndex: -1}
	if err := t.load(); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *Tracker) Path() string { return t.path }

func (t *Tracker) load() error {
	f, err := os.Open(t.path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	// Subjects are short, but allow generous lines.
	scanner.Buffer(make([]byte, 4096), 1024*1024)
	for scanner.Scan() {
		if rec, ok := parseLine(scanner.Text()); ok {
			t.records = append(t.records, rec)
		}
	}
	return scanner.Err()
}

func parseLine(line string) (Record, bool) {
	line = strings.TrimSpace(line)
	if line == "" {
		return Record{}, false
	}
	fields := strings.Fields(line)
	if len(fields) < 4 {
		return Record{}, false
	}
	start, err := parseTimestamp(fields[0])
	if err != nil {
		return Record{}, false
	}
	end, err := parseTimestamp(fields[1])
	if err != nil {
		return Record{}, false
	}
	tag := fields[len(fields)-1]
	if !strings.HasPrefix(tag, "#") {
		return Record{}, false
	}
	subject := strings.Join(fields[2:len(fields)-1], " ")
	if subject == "" {
		subject = defaultName
	}
	if end.Before(start) {
		end = start
	}
	return Record{Start: start, End: end, Subject: subject, Tag: tag}, true
}

func parseTimestamp(s string) (time.Time, error) {
	if ts, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return ts, nil
	}
	return time.Parse(time.RFC3339, s)
}

func normalizeTag(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return TagWorking
	}
	if !strings.HasPrefix(tag, "#") {
		// Accept bare OpenTogg tag names as a convenience.
		switch strings.ToLower(tag) {
		case "relax":
			return TagRelax
		case "working":
			return TagWorking
		case "hiperfoco", "hyperfocus":
			return TagHiperfoco
		default:
			tag = "#" + tag
		}
	}
	return tag
}

func normalizeSubject(subject string) string {
	subject = strings.TrimSpace(strings.ReplaceAll(subject, "\n", " "))
	subject = strings.Join(strings.Fields(subject), " ")
	if subject == "" {
		return defaultName
	}
	return subject
}

// Track records activity at at. Same subject/tag updates the active line's end
// timestamp in place; a subject/tag change finalizes the previous line and
// appends a new active line.
func (t *Tracker) Track(at time.Time, subject, tag string) error {
	if at.IsZero() {
		at = time.Now()
	}
	subject = normalizeSubject(subject)
	tag = normalizeTag(tag)

	t.mu.Lock()
	defer t.mu.Unlock()

	if t.activeIndex >= 0 && t.activeIndex < len(t.records) {
		active := &t.records[t.activeIndex]
		if active.Subject == subject && active.Tag == tag {
			if at.After(active.End) {
				active.End = at
				return t.saveLocked()
			}
			return nil
		}
		if at.Before(active.Start) {
			at = active.Start
		}
		active.End = at
		t.activeIndex = -1
	}
	rec := Record{Start: at, End: at, Subject: subject, Tag: tag}
	t.records = append(t.records, rec)
	t.activeIndex = len(t.records) - 1
	return t.saveLocked()
}

// Update is an alias for Track used by callers that refresh an active session.
func (t *Tracker) Update(at time.Time, subject, tag string) error {
	return t.Track(at, subject, tag)
}

// Close finalizes the active interval at at (clamped to its start). It is
// idempotent when no interval is active.
func (t *Tracker) Close(at time.Time) error {
	if at.IsZero() {
		at = time.Now()
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.activeIndex < 0 || t.activeIndex >= len(t.records) {
		return nil
	}
	active := &t.records[t.activeIndex]
	if at.Before(active.Start) {
		at = active.Start
	}
	active.End = at
	t.activeIndex = -1
	return t.saveLocked()
}

// Active returns a copy of the in-progress interval, if any.
func (t *Tracker) Active() (Record, bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.activeIndex < 0 || t.activeIndex >= len(t.records) {
		return Record{}, false
	}
	return t.records[t.activeIndex], true
}

// Records returns a copy of every interval stored in the file.
func (t *Tracker) Records() []Record {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]Record, len(t.records))
	copy(out, t.records)
	return out
}

func (t *Tracker) saveLocked() error {
	dir := filepath.Dir(t.path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("create focus-time directory: %w", err)
	}
	var b strings.Builder
	for _, rec := range t.records {
		fmt.Fprintf(&b, "%s %s %s %s\n",
			rec.Start.Format(time.RFC3339),
			rec.End.Format(time.RFC3339),
			normalizeSubject(rec.Subject),
			normalizeTag(rec.Tag),
		)
	}
	tmp, err := os.CreateTemp(dir, ".focus-time-*.tmp")
	if err != nil {
		return fmt.Errorf("create focus-time temp file: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() { _ = os.Remove(tmpName) }
	if _, err := tmp.WriteString(b.String()); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("write focus-time temp file: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		cleanup()
		return fmt.Errorf("sync focus-time temp file: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("close focus-time temp file: %w", err)
	}
	if err := os.Chmod(tmpName, 0o644); err != nil {
		cleanup()
		return fmt.Errorf("chmod focus-time temp file: %w", err)
	}
	if err := os.Rename(tmpName, t.path); err != nil {
		// On platforms where rename cannot replace an existing file, remove the
		// destination first and retry once.
		_ = os.Remove(t.path)
		if err2 := os.Rename(tmpName, t.path); err2 != nil {
			cleanup()
			return fmt.Errorf("replace focus-time file: %w (retry: %v)", err, err2)
		}
	}
	return nil
}

// ReadRecords parses a focus-time file without opening a tracker.
func ReadRecords(path string) ([]Record, error) {
	t, err := Open(path)
	if err != nil {
		return nil, err
	}
	return t.Records(), nil
}

// RecentFocusDuration reconstructs the current continuous focus duration from
// local records, using the same idle-timeout rule as the OpenTogg fallback.
func RecentFocusDuration(records []Record, now time.Time, idleTimeout time.Duration) time.Duration {
	type span struct{ start, end time.Time }
	spans := make([]span, 0, len(records))
	for _, r := range records {
		if r.Start.IsZero() || r.End.IsZero() || !r.End.After(r.Start) {
			continue
		}
		start, end := r.Start, r.End
		if end.After(now) {
			end = now
		}
		if !end.After(start) {
			continue
		}
		spans = append(spans, span{start: start, end: end})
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
