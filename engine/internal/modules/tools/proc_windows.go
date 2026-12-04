//go:build windows

package tools

import (
	"os/exec"
	"strconv"
)

// detach needs nothing on Windows: kill stops the whole tree.
func detach(*exec.Cmd) {}

// kill stops a command and everything it started.
func kill(cmd *exec.Cmd) {
	if cmd.Process != nil {
		_ = exec.Command("taskkill", "/T", "/F", "/PID", strconv.Itoa(cmd.Process.Pid)).Run()
		_ = cmd.Process.Kill()
	}
}
