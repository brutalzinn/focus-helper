//go:build unix

package plugins

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"focus-helper/src/pkg/models"
)

func TestStartStopsChildProcessesOnShutdown(t *testing.T) {
	t.Setenv("FOCUSHELPER_PLUGIN_PGID_FILE", filepath.Join(t.TempDir(), "pgids.txt"))
	pidfile := filepath.Join(t.TempDir(), "child.pid")
	script := fmt.Sprintf(`sleep 60 & echo $! > %q; wait`, pidfile)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	Start(ctx, &wg, []models.PluginConfig{{Name: "tree", Command: "/bin/sh", Args: []string{"-c", script}}})

	var childPID int
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		data, err := os.ReadFile(pidfile)
		if err == nil {
			if pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data))); parseErr == nil && pid > 0 {
				childPID = pid
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if childPID == 0 {
		cancel()
		wg.Wait()
		t.Fatal("child process did not start")
	}

	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("plugin supervisor did not stop")
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(childPID, 0); err != nil {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("child process %d survived plugin shutdown", childPID)
}

// Requirement (d): a plugin that ignores SIGTERM is escalated to SIGKILL after
// StopTimeout, reaping the whole process group (leader + child).
func TestProcessGroupCleanupEscalatesToSIGKILL(t *testing.T) {
	t.Setenv("FOCUSHELPER_PLUGIN_PGID_FILE", filepath.Join(t.TempDir(), "pgids.txt"))
	origTimeout := StopTimeout
	StopTimeout = 250 * time.Millisecond
	defer func() { StopTimeout = origTimeout }()

	pidfile := filepath.Join(t.TempDir(), "child.pid")
	// The shell and its sleep child both ignore SIGTERM.
	script := fmt.Sprintf(`trap '' TERM; sleep 60 & echo $! > %q; wait`, pidfile)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	Start(ctx, &wg, []models.PluginConfig{{Name: "ignore-term", Command: "/bin/sh", Args: []string{"-c", script}}})

	var childPID int
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if data, err := os.ReadFile(pidfile); err == nil {
			if pid, err := strconv.Atoi(strings.TrimSpace(string(data))); err == nil && pid > 0 {
				childPID = pid
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if childPID == 0 {
		cancel()
		wg.Wait()
		t.Fatal("child process did not start")
	}

	start := time.Now()
	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("plugin supervisor did not stop after SIGKILL escalation")
	}
	elapsed := time.Since(start)
	if elapsed < StopTimeout-50*time.Millisecond {
		t.Errorf("stopped in %v before SIGKILL timeout %v", elapsed, StopTimeout)
	}

	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(childPID, 0); err != nil {
			if ids := PersistedPGIDs(); len(ids) != 0 {
				t.Fatalf("PGID file not cleared after shutdown: %v", ids)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("child process %d survived SIGTERM->SIGKILL plugin shutdown", childPID)
}

// Requirement (d): startup reaps process groups persisted by a previous crashed
// run, and an empty plugin list is valid.
func TestStartReapsLeftoverProcessGroups(t *testing.T) {
	pgidFile := filepath.Join(t.TempDir(), "pgids.txt")
	t.Setenv("FOCUSHELPER_PLUGIN_PGID_FILE", pgidFile)
	origTimeout := StopTimeout
	StopTimeout = 500 * time.Millisecond
	defer func() { StopTimeout = origTimeout }()

	cmd := exec.Command("/bin/sh", "-c", "exec sleep 60")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()
	if err := os.WriteFile(pgidFile, []byte(strconv.Itoa(pgid)+"\n"), 0o644); err != nil {
		cancelErr := cmd.Process.Kill()
		<-waitCh
		_ = cancelErr
		t.Fatal(err)
	}

	var wg sync.WaitGroup
	Start(context.Background(), &wg, nil) // zero plugins must also reap leftovers

	select {
	case <-waitCh:
	case <-time.After(3 * time.Second):
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		t.Fatalf("leftover process group %d was not reaped on startup", pgid)
	}
	if ids := PersistedPGIDs(); len(ids) != 0 {
		t.Fatalf("PGID file after startup reap = %v, want empty", ids)
	}
}

// Requirement (d): active PGIDs are tracked while a plugin runs.
func TestStartTracksActivePGID(t *testing.T) {
	t.Setenv("FOCUSHELPER_PLUGIN_PGID_FILE", filepath.Join(t.TempDir(), "pgids.txt"))
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	Start(ctx, &wg, []models.PluginConfig{{Name: "sleep", Command: "/bin/sleep", Args: []string{"60"}}})

	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ids := PersistedPGIDs(); len(ids) == 1 && ids[0] > 0 {
			cancel()
			wg.Wait()
			if ids := PersistedPGIDs(); len(ids) != 0 {
				t.Fatalf("PGID still tracked after stop: %v", ids)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	wg.Wait()
	t.Fatal("running plugin PGID was not tracked")
}
