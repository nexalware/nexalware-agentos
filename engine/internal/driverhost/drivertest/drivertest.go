// Package drivertest builds the test driver for tests that need a real driver process.
package drivertest

import (
	"os/exec"
	"path/filepath"
	"runtime"
)

// Build compiles the test model driver into dir and returns its path.
func Build(dir string) (string, error) {
	return build(dir, "testdriver")
}

// BuildTool compiles the test tool driver, made with the driver kit, into dir and returns its path.
func BuildTool(dir string) (string, error) {
	return build(dir, "testtooldriver")
}

// build compiles one of the test drivers into dir.
func build(dir, name string) (string, error) {
	path := filepath.Join(dir, name)
	if runtime.GOOS == "windows" {
		path += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", path, "github.com/nexalware/nexalware-agentos/engine/internal/driverhost/"+name)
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
