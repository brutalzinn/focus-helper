package plugins

import (
	"context"
	"focus-helper/src/pkg/models"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestResolve(t *testing.T) {
	base := filepath.FromSlash("/opt/fh")
	if got := resolve(base, "goboeing/bin/goboeing"); got != filepath.Join(base, "goboeing/bin/goboeing") {
		t.Errorf("relative: %s", got)
	}
	abs, _ := filepath.Abs("x")
	if got := resolve(base, abs); got != abs {
		t.Errorf("absolute: %s", got)
	}
	if got := resolve(base, ""); got != "" {
		t.Errorf("empty: %s", got)
	}
}

// A plugin that exits is started again, and cancel stops it.
func TestStartRestartsAndStops(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	RestartDelay = 50 * time.Millisecond
	marks := filepath.Join(t.TempDir(), "runs")
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	Start(ctx, &wg, []models.PluginConfig{{
		Name: "echo", Command: "/bin/sh", Args: []string{"-c", "echo run >> " + marks},
	}})

	deadline := time.Now().Add(3 * time.Second)
	for runs(marks) < 3 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	if n := runs(marks); n < 3 {
		t.Fatalf("plugin ran %d times, want at least 3", n)
	}

	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("plugins did not stop after cancel")
	}
}

func TestStartSkipsDisabledPlugins(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	t.Setenv("FOCUSHELPER_PLUGIN_PGID_FILE", filepath.Join(t.TempDir(), "pgids.txt"))
	mark := filepath.Join(t.TempDir(), "ran")
	disabled := false
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	Start(ctx, &wg, []models.PluginConfig{{
		Name: "disabled", Command: "/bin/sh", Args: []string{"-c", "echo ran > " + mark}, Enabled: &disabled,
	}})
	time.Sleep(100 * time.Millisecond)
	cancel()
	wg.Wait()
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("disabled plugin was launched")
	}
}

// A running plugin is stopped on cancel.
func TestStartStopsLongRunning(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sleep")
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	Start(ctx, &wg, []models.PluginConfig{{Name: "sleep", Command: "/bin/sleep", Args: []string{"60"}}})
	time.Sleep(100 * time.Millisecond)

	cancel()
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("long-running plugin did not stop")
	}
}

func runs(path string) int {
	b, _ := os.ReadFile(path)
	return strings.Count(string(b), "run")
}
