//go:build windows

package driverhost

import (
	"os/exec"
	"time"
)

// configure needs nothing extra on Windows; the driver exits when its input closes.
func configure(*exec.Cmd) {}

// terminate waits for the driver to exit after its input closed, then kills it after the grace period.
func terminate(cmd *exec.Cmd, exited <-chan struct{}) {
	select {
	case <-exited:
	case <-time.After(stopGrace):
		_ = cmd.Process.Kill()
		<-exited
	}
}
