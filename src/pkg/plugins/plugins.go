// Package plugins runs optional plugin processes for as long as focus-helper runs.
package plugins

import (
	"context"
	"focus-helper/src/pkg/models"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// RestartDelay is the wait before a plugin that exited is started again.
var RestartDelay = 5 * time.Second

// StopTimeout is how long a plugin process group gets to exit after SIGTERM
// before focus-helper escalates to SIGKILL. It is a var so tests can shorten it.
var StopTimeout = 5 * time.Second

// Start runs every enabled plugin until ctx is cancelled, restarting any that
// exit. Leftover process groups recorded by a previous (possibly crashed) run
// are reaped first. Passing an empty list is valid: plugins are optional.
func Start(ctx context.Context, wg *sync.WaitGroup, list []models.PluginConfig) {
	ReapLeftoverGroups(StopTimeout)
	base := exeDir()
	for _, p := range list {
		if !p.IsEnabled() {
			log.Printf("Plugin %s: disabled, skipping", p.Name)
			continue
		}
		wg.Add(1)
		go func(p models.PluginConfig) {
			defer wg.Done()
			supervise(ctx, p, base)
		}(p)
	}
}

func supervise(ctx context.Context, p models.PluginConfig, base string) {
	for {
		if ctx.Err() != nil {
			return
		}
		cmd := command(ctx, p, base)
		log.Printf("Plugin %s: starting %s", p.Name, cmd.Path)
		if err := cmd.Start(); err != nil {
			if ctx.Err() != nil {
				log.Printf("Plugin %s: stopped", p.Name)
				return
			}
			log.Printf("Plugin %s: start failed (%v), restarting in %s", p.Name, err, RestartDelay)
			if !waitRestart(ctx) {
				return
			}
			continue
		}
		pgid := processGroupID(cmd)
		trackPGID(pgid)
		done := make(chan error, 1)
		go func() { done <- cmd.Wait() }()

		select {
		case err := <-done:
			// Leader exited; reap any children it left behind in its group.
			terminateProcessGroup(pgid, StopTimeout)
			untrackPGID(pgid)
			if ctx.Err() != nil {
				log.Printf("Plugin %s: stopped", p.Name)
				return
			}
			log.Printf("Plugin %s: exited (%v), restarting in %s", p.Name, err, RestartDelay)
			if !waitRestart(ctx) {
				return
			}
		case <-ctx.Done():
			terminateProcessGroup(pgid, StopTimeout)
			select {
			case <-done:
			case <-time.After(StopTimeout + time.Second):
			}
			untrackPGID(pgid)
			log.Printf("Plugin %s: stopped", p.Name)
			return
		}
	}
}

func waitRestart(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(RestartDelay):
		return true
	}
}

func command(ctx context.Context, p models.PluginConfig, base string) *exec.Cmd {
	_ = ctx // lifecycle is handled by supervise via the plugin process group
	cmd := exec.Command(resolve(base, p.Command), p.Args...)
	cmd.Dir = resolve(base, p.Dir)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	configureProcessGroup(cmd)
	return cmd
}

// resolve makes a relative path relative to the focushelper binary's folder.
func resolve(base, path string) string {
	if path == "" || filepath.IsAbs(path) {
		return path
	}
	return filepath.Join(base, path)
}

func exeDir() string {
	exe, err := os.Executable()
	if err != nil {
		return "."
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	return filepath.Dir(exe)
}

// PGIDFile is where active plugin process-group IDs are persisted so a later
// startup can reap groups left behind by a crashed/killed focus-helper.
func PGIDFile() string {
	if path := strings.TrimSpace(os.Getenv("FOCUSHELPER_PLUGIN_PGID_FILE")); path != "" {
		return path
	}
	stateDir := strings.TrimSpace(os.Getenv("FOCUSHELPER_STATE_DIR"))
	if stateDir == "" {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			stateDir = filepath.Join(home, ".local", "state", "focushelper")
		} else {
			stateDir = "."
		}
	}
	return filepath.Join(stateDir, "plugin-pgids.txt")
}

var pgidMu sync.Mutex

func trackPGID(pgid int) {
	if pgid <= 0 {
		return
	}
	pgidMu.Lock()
	defer pgidMu.Unlock()
	ids := readPGIDsLocked()
	if !containsInt(ids, pgid) {
		ids = append(ids, pgid)
		sort.Ints(ids)
		writePGIDsLocked(ids)
	}
}

func untrackPGID(pgid int) {
	if pgid <= 0 {
		return
	}
	pgidMu.Lock()
	defer pgidMu.Unlock()
	ids := readPGIDsLocked()
	out := ids[:0]
	for _, id := range ids {
		if id != pgid {
			out = append(out, id)
		}
	}
	writePGIDsLocked(out)
}

func readPGIDsLocked() []int {
	data, err := os.ReadFile(PGIDFile())
	if err != nil {
		return nil
	}
	seen := map[int]bool{}
	var out []int
	for _, field := range strings.Fields(string(data)) {
		pgid, err := strconv.Atoi(field)
		if err == nil && pgid > 0 && !seen[pgid] {
			seen[pgid] = true
			out = append(out, pgid)
		}
	}
	sort.Ints(out)
	return out
}

func writePGIDsLocked(ids []int) {
	path := PGIDFile()
	if len(ids) == 0 {
		_ = os.Remove(path)
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		log.Printf("Plugin PGID file directory failed: %v", err)
		return
	}
	var b strings.Builder
	for _, id := range ids {
		b.WriteString(strconv.Itoa(id))
		b.WriteByte('\n')
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".plugin-pgids-*.tmp")
	if err != nil {
		log.Printf("Plugin PGID file temp failed: %v", err)
		return
	}
	name := tmp.Name()
	if _, err := tmp.WriteString(b.String()); err == nil {
		_ = tmp.Close()
		_ = os.Chmod(name, 0o644)
		if err := os.Rename(name, path); err != nil {
			_ = os.Remove(name)
		}
	} else {
		_ = tmp.Close()
		_ = os.Remove(name)
	}
}

// PersistedPGIDs returns the process-group IDs currently recorded on disk.
func PersistedPGIDs() []int {
	pgidMu.Lock()
	defer pgidMu.Unlock()
	return append([]int(nil), readPGIDsLocked()...)
}

// ReapLeftoverGroups terminates process groups persisted by a previous run
// (SIGTERM -> SIGKILL after timeout) and clears the PGID file.
func ReapLeftoverGroups(timeout time.Duration) {
	if timeout <= 0 {
		timeout = StopTimeout
	}
	ids := PersistedPGIDs()
	if len(ids) == 0 {
		return
	}
	var wg sync.WaitGroup
	for _, pgid := range ids {
		if pgid <= 0 || isOwnProcessGroup(pgid) {
			continue
		}
		wg.Add(1)
		go func(pgid int) {
			defer wg.Done()
			log.Printf("Plugin: reaping leftover process group %d", pgid)
			terminateProcessGroup(pgid, timeout)
		}(pgid)
	}
	wg.Wait()
	pgidMu.Lock()
	writePGIDsLocked(nil)
	pgidMu.Unlock()
}

func containsInt(list []int, want int) bool {
	for _, v := range list {
		if v == want {
			return true
		}
	}
	return false
}
