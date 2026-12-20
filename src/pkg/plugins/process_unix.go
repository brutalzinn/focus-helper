//go:build unix

package plugins

import (
	"os"
	"os/exec"
	"syscall"
	"time"
)

func configureProcessGroup(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func processGroupID(cmd *exec.Cmd) int {
	if cmd == nil || cmd.Process == nil {
		return 0
	}
	return cmd.Process.Pid
}

func isOwnProcessGroup(pgid int) bool {
	return pgid > 0 && pgid == syscall.Getpgrp()
}

func processGroupAlive(pgid int) bool {
	if pgid <= 0 {
		return false
	}
	err := syscall.Kill(-pgid, 0)
	return err == nil || err == syscall.EPERM
}

// terminateProcessGroup asks the whole plugin process group to stop with
// SIGTERM, waits up to timeout, then escalates to SIGKILL.
func terminateProcessGroup(pgid int, timeout time.Duration) {
	if pgid <= 0 || !processGroupAlive(pgid) {
		return
	}
	_ = syscall.Kill(-pgid, syscall.SIGTERM)
	if timeout <= 0 {
		timeout = time.Millisecond
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if !processGroupAlive(pgid) {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	if processGroupAlive(pgid) {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		deadline = time.Now().Add(500 * time.Millisecond)
		for time.Now().Before(deadline) && processGroupAlive(pgid) {
			time.Sleep(10 * time.Millisecond)
		}
	}
}

func signalPlugin(cmd *exec.Cmd) error {
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	pgid := cmd.Process.Pid
	if err := syscall.Kill(-pgid, syscall.SIGTERM); err == nil {
		return nil
	}
	return cmd.Process.Signal(os.Interrupt)
}

func killPluginProcess(cmd *exec.Cmd) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	_ = cmd.Process.Kill()
}
