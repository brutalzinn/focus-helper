// Package plugins runs goboeing, goyoutube and other plugin processes for as long as focus-helper runs.
package plugins

import (
	"context"
	"focus-helper/src/pkg/models"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"time"
)

// RestartDelay is the wait before a plugin that exited is started again.
var RestartDelay = 5 * time.Second

// StopTimeout is how long a plugin gets to exit after the stop signal before it is killed.
const StopTimeout = 5 * time.Second

// Start runs every plugin until ctx is cancelled, restarting any that exit.
func Start(ctx context.Context, wg *sync.WaitGroup, list []models.PluginConfig) {
	base := exeDir()
	for _, p := range list {
		wg.Add(1)
		go func(p models.PluginConfig) {
			defer wg.Done()
			supervise(ctx, p, base)
		}(p)
	}
}

func supervise(ctx context.Context, p models.PluginConfig, base string) {
	for {
		cmd := command(ctx, p, base)
		log.Printf("Plugin %s: starting %s", p.Name, cmd.Path)
		err := cmd.Run()
		if ctx.Err() != nil {
			log.Printf("Plugin %s: stopped", p.Name)
			return
		}
		log.Printf("Plugin %s: exited (%v), restarting in %s", p.Name, err, RestartDelay)
		select {
		case <-ctx.Done():
			return
		case <-time.After(RestartDelay):
		}
	}
}

func command(ctx context.Context, p models.PluginConfig, base string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, resolve(base, p.Command), p.Args...)
	cmd.Dir = resolve(base, p.Dir)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	// ask nicely first; Kill after StopTimeout. Windows has no interrupt, so it is killed.
	cmd.Cancel = func() error {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			return cmd.Process.Kill()
		}
		return nil
	}
	cmd.WaitDelay = StopTimeout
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
