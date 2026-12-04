package tools

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// bwrapWorks reports whether bubblewrap is installed and this computer lets it make a sandbox; some
// systems turn off what it needs.
func bwrapWorks() bool {
	program, err := exec.LookPath("bwrap")
	if err != nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, program, "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc",
		"--unshare-net", "--unshare-pid", "--die-with-parent", "--", "true").Run() == nil
}

// bwrap returns the bubblewrap command that runs a command on Linux with the same rules as on macOS:
// the whole computer read-only, changes only in the writable folders, temporary folders and caches,
// never the engine's files or keys, no reading of keys, and no internet unless allowed.
func (t *terminal) bwrap(writable []string, network bool, folder string) []string {
	args := []string{"bwrap", "--ro-bind", "/", "/", "--dev", "/dev", "--proc", "/proc", "--unshare-pid", "--die-with-parent", "--new-session"}
	home := t.s.home
	if folders, limited := t.s.usable(); limited && home != "" && !slices.ContainsFunc(folders, func(f string) bool { return inside(f, home) }) {
		args = append(args, "--tmpfs", home)
		entries, _ := os.ReadDir(home)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") {
				p := filepath.Join(home, e.Name())
				args = append(args, "--ro-bind-try", p, p)
			}
		}
		for _, f := range folders {
			args = append(args, "--ro-bind-try", f, f)
		}
	}
	if home != "" {
		for _, c := range []string{".cache", "go/pkg", ".npm", ".cargo/registry", ".gradle/caches"} {
			writable = append(writable, filepath.Join(home, c))
		}
	}
	for _, w := range writable {
		if _, err := os.Stat(w); err == nil {
			args = append(args, "--bind", w, w)
		}
	}
	var hidden []string
	if home != "" {
		for _, f := range secretFolders {
			hidden = append(hidden, filepath.Join(home, f))
		}
		for _, h := range secretHomes {
			hidden = append(hidden, filepath.Join(home, h))
		}
	}
	if t.s.engine != "" {
		hidden = append(hidden, t.s.engine)
	}
	for _, dir := range []string{t.s.start, folder} {
		hidden = append(hidden, filepath.Join(dir, ".nexalware"))
	}
	for _, h := range hidden {
		if info, err := os.Stat(h); err == nil && info.IsDir() {
			args = append(args, "--tmpfs", h, "--remount-ro", h)
		}
	}
	for _, dir := range []string{t.s.start, folder} {
		for _, f := range keyFiles(dir) {
			args = append(args, "--ro-bind", "/dev/null", f)
		}
		if toml := filepath.Join(dir, "nexalware.toml"); fileExists(toml) {
			args = append(args, "--ro-bind", toml, toml)
		}
	}
	if !network {
		args = append(args, "--unshare-net")
	}
	return append(args, "--chdir", folder, "--")
}

// keyFiles finds files that usually hold keys in a folder and the folders just inside it.
func keyFiles(dir string) []string {
	var found []string
	seen := 0
	_ = filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		seen++
		if seen > 5000 {
			return filepath.SkipAll
		}
		rel, _ := filepath.Rel(dir, p)
		if d.IsDir() {
			if rel != "." && (strings.Count(rel, string(filepath.Separator)) >= 2 || d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == ".venv") {
				return filepath.SkipDir
			}
			return nil
		}
		if secretNames.MatchString(d.Name()) && !notSecret.MatchString(d.Name()) {
			found = append(found, p)
		}
		return nil
	})
	return found
}

// fileExists reports whether a file is there.
func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}
