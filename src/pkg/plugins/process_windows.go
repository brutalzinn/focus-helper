//go:build windows

package plugins

import (
	"os"
	"os/exec"
	"time"
)

func configureProcessGroup(*exec.Cmd) {}

func processGroupID(cmd *exec.Cmd) int {
	if cmd == nil || cmd.Process == nil {
		return 0
	}
	return cmd.Process.Pid
}

func isOwnProcessGroup(int) bool { return false }

func terminateProcessGroup(pgid int, _ time.Duration) {
	if pgid <= 0 {
		return
	}
	if p, err := os.FindProcess(pgid); err == nil && p != nil {
		_ = p.Kill()
	}
}

func signalPlugin(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	if err := cmd.Process.Signal(os.Interrupt); err == nil {
		return nil
	}
	return cmd.Process.Kill()
}

func killPluginProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
}
