package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
)

func privateHome(t *testing.T) (*Session, string) {
	t.Helper()
	if runtime.GOOS != "darwin" {
		t.Skip("only macOS keeps folders private")
	}
	home := t.TempDir()
	desktop := filepath.Join(home, "Desktop")
	if err := os.Mkdir(desktop, 0o700); err != nil {
		t.Fatal(err)
	}
	s := sessionIn(t, home)
	s.home = home
	t.Setenv("__CFBundleIdentifier", "com.microsoft.VSCode")
	opened := openSettings
	openSettings = func(context.Context, string) bool { return true }
	private := keptPrivate
	keptPrivate = func(folder string) bool { return folder == desktop }
	t.Cleanup(func() { openSettings, keptPrivate = opened, private })
	return s, desktop
}

func TestAFolderMacOSKeepsPrivateIsExplainedNotGuessed(t *testing.T) {
	s, desktop := privateHome(t)
	if err := os.Chmod(desktop, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(desktop, 0o700) })
	var mu sync.Mutex
	var told []string
	ctx := WithTell(t.Context(), func(m string) {
		mu.Lock()
		told = append(told, m)
		mu.Unlock()
	})
	list := byName(fileTools(s))["list_folder"]

	_, err := list.Run(ctx, json.RawMessage(`{"path":"`+desktop+`"}`))

	if err == nil || !strings.Contains(err.Error(), "open your Desktop folder") ||
		!strings.Contains(err.Error(), "Files and Folders → Visual Studio Code, then turn on Desktop Folder") ||
		!strings.Contains(err.Error(), "do not try again") {
		t.Errorf("error = %v", err)
	}
	_, _ = list.Run(ctx, json.RawMessage(`{"path":"`+desktop+`"}`))
	mu.Lock()
	defer mu.Unlock()
	if len(told) != 1 || !strings.Contains(told[0], "did not let the agent open your Desktop folder") ||
		!strings.Contains(told[0], "System Settings is now open") {
		t.Errorf("the person was told %q", told)
	}
}

func TestOtherRefusalsAreNotBlamedOnMacOS(t *testing.T) {
	s, _ := privateHome(t)
	other := filepath.Join(s.home, "Desktop", "locked")
	if err := os.Mkdir(other, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(other, 0o700) })
	keptPrivate = func(string) bool { return false }

	_, err := byName(fileTools(s))["list_folder"].Run(t.Context(), json.RawMessage(`{"path":"`+other+`"}`))

	if err == nil || strings.Contains(err.Error(), "macOS") || !strings.Contains(err.Error(), "does not allow access") {
		t.Errorf("error = %v", err)
	}
}

func TestCommandsThatNamePrivateFoldersAreKnown(t *testing.T) {
	s, _ := privateHome(t)
	for command, want := range map[string][]string{
		"ls ~/Desktop":                               {"files:Desktop"},
		"cat $HOME/Documents/a.txt":                  {"files:Documents"},
		"du -sh ${HOME}/Downloads ~/Desktop":         {"files:Desktop", "files:Downloads"},
		"ls " + s.home + "/Library/Mobile Documents": {"files:" + filepath.Join("Library", "Mobile Documents")},
		"ls ~/projects":                              nil,
	} {
		var keys []string
		for _, q := range s.privateIn(command) {
			keys = append(keys, q.key)
		}
		if !slices.Equal(keys, want) {
			t.Errorf("%s: %v, want %v", command, keys, want)
		}
	}
}

func TestACommandIsWrittenOnceInWhatItNeeds(t *testing.T) {
	s := sessionIn(t, t.TempDir())
	if s.boxed() == noSandbox {
		t.Skip("needs a sandbox")
	}
	s.free = true
	s.readWeb = true
	command := "curl -s https://example.com -o page.html; grep title page.html"
	needs := needsOf(t, byName(terminalTools(s))["run_command"], `{"command":"`+command+`","network":true}`)
	all := ""
	for _, n := range needs {
		all += n.Words + "\n"
	}
	if strings.Count(all, command) != 1 {
		t.Errorf("the command is written %d times:\n%s", strings.Count(all, command), all)
	}
}
