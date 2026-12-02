// Package drivertest builds the test driver for tests that need a real driver process.
package drivertest

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// Build compiles the test driver into dir and returns its path.
func Build(dir string) (string, error) {
	path := filepath.Join(dir, "testdriver")
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", path, "github.com/nexalware/agentos/engine/internal/driverhost/testdriver")
	if out, err := cmd.CombinedOutput(); err != nil {
		return "", &BuildError{Output: string(out), Err: err}
	}
	return path, nil
}

// BuildError is a failed build with the compiler's output.
type BuildError struct {
	Output string
	Err    error
}

// Error returns the cause and the compiler's output.
func (e *BuildError) Error() string {
	return e.Err.Error() + ": " + e.Output
}
