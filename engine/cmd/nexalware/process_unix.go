//go:build !windows

package main

import (
	"errors"
	"os/exec"
	"syscall"
)

// detach starts the engine in its own session so it outlives the terminal.
func detach(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
}

// alive reports whether a process exists.
func alive(pid int) bool {
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// terminate asks a process to stop gracefully.
func terminate(pid int) error {
	return syscall.Kill(pid, syscall.SIGTERM)
}

// kill stops a process immediately.
func kill(pid int) error {
	return syscall.Kill(pid, syscall.SIGKILL)
}
