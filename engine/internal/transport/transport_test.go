package transport

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestUnixSocketIsOwnerOnlyAndReplacesAStaleOne(t *testing.T) {
	dir, err := os.MkdirTemp("", "nx")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "run", "engine.sock")
	os.MkdirAll(filepath.Dir(path), 0o700)
	os.WriteFile(path, []byte("stale"), 0o600)

	listener, err := Listen("unix:" + path)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 || info.Mode()&os.ModeSocket == 0 {
		t.Fatalf("socket = %v, %v", info.Mode(), err)
	}
}

func TestTooLongSocketPathIsExplained(t *testing.T) {
	_, err := Listen("unix:/" + strings.Repeat("x", 200))
	if err == nil || !strings.Contains(err.Error(), "tcp:127.0.0.1") {
		t.Fatalf("err = %v", err)
	}
}
