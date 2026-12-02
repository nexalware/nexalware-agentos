//go:build unix

package driverhost

import (
	"os/exec"
	"syscall"
	"time"
)

// configure runs the driver in its own process group, so stopping it also stops its children.
func configure(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

// terminate asks the driver's process group to exit, then kills it after the grace period.
func terminate(cmd *exec.Cmd, exited <-chan struct{}) {
	pgid := -cmd.Process.Pid
	_ = syscall.Kill(pgid, syscall.SIGTERM)
	select {
	case <-exited:
		_ = syscall.Kill(pgid, syscall.SIGKILL)
	case <-time.After(stopGrace):
		_ = syscall.Kill(pgid, syscall.SIGKILL)
		<-exited
	}
}
