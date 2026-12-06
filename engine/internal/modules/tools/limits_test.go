package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
)

// limited returns a toolbox whose owner lets agents use only the given folders.
func limited(t *testing.T, folders ...string) *Module {
	t.Helper()
	m := NewModule()
	m.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	m.SetScratch()
	if err := m.Reload(kernel.Env{Settings: &Settings{Permissions: PermissionSettings{AgentsCanOnlyUse: folders}}}); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAgentsStayInsideTheOwnersFolders(t *testing.T) {
	base := t.TempDir()
	allowed, other := filepath.Join(base, "projects"), filepath.Join(base, "private")
	write(t, filepath.Join(allowed, "app", "main.go"), "package main")
	write(t, filepath.Join(other, "diary.txt"), "dear diary")
	m := limited(t, allowed)

	if _, err := m.Open(other, "worker"); err == nil || !strings.Contains(err.Error(), "agents_can_only_use") {
		t.Errorf("a program outside the owner's folders started: %v", err)
	}
	s, err := m.Open(filepath.Join(allowed, "app"), "worker")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	files := byName(fileTools(s))
	diary := filepath.Join(other, "diary.txt")
	for name, arguments := range map[string]string{
		"read_file":  args(map[string]any{"path": diary}),
		"write_file": args(map[string]any{"path": diary, "content": "x"}),
		"delete":     args(map[string]any{"path": diary}),
		"copy":       args(map[string]any{"from": diary, "to": "diary.txt"}),
	} {
		if _, err := files[name].Needs(json.RawMessage(arguments)); err == nil || !strings.Contains(err.Error(), "agents_can_only_use") {
			t.Errorf("%s outside the owner's folders: %v", name, err)
		}
		if _, err := callApproved(t, files[name], arguments); err == nil {
			t.Errorf("%s outside the owner's folders ran even with a yes", name)
		}
	}
	sibling := args(map[string]any{"path": filepath.Join(allowed, "web", "index.html"), "content": "hi"})
	if needs := needsOf(t, files["write_file"], sibling); len(needs) != 1 || needs[0].Kind != NeedChange {
		t.Errorf("another folder inside the owner's folders should ask, not refuse: %+v", needs)
	}
	run := byName(terminalTools(s))["run_command"]
	for _, arguments := range []string{
		args(map[string]any{"command": "ls", "folder": other}),
		args(map[string]any{"command": "ls", "write_folders": []string{other}}),
	} {
		if _, err := run.Needs(json.RawMessage(arguments)); err == nil || !strings.Contains(err.Error(), "agents_can_only_use") {
			t.Errorf("%s: %v", arguments, err)
		}
	}
	for _, bad := range []string{"relative/folder", filepath.Join(base, "missing")} {
		if _, err := policyOf(Settings{Permissions: PermissionSettings{AgentsCanOnlyUse: []string{bad}}}); err == nil {
			t.Errorf("%s was accepted", bad)
		}
	}
	if s.boxed() == seatbelt && s.home != "" {
		profile, err := (&terminal{s: s}).profile(nil, false)
		if err != nil || !strings.Contains(profile, "(deny file-read* (subpath \""+s.home+"\"))") {
			t.Errorf("the sandbox does not keep commands out of the home folder: %v\n%s", err, profile)
		}
		documents := filepath.Join(s.home, "Documents")
		if _, err := os.Stat(documents); err == nil {
			out, err := call(t, run, args(map[string]any{"command": "ls " + documents + " && echo listed; ls ~ >/dev/null && echo home-ok"}))
			if err != nil || strings.Contains(out["output"].(string), "listed") || !strings.Contains(out["output"].(string), "home-ok") {
				t.Errorf("a command read a folder outside the owner's folders: %v, %v", out, err)
			}
		}
		if _, err := exec.LookPath("git"); err == nil {
			if out, _ := call(t, run, `{"command":"git --version"}`); out["exit_code"] != 0.0 {
				t.Errorf("programs no longer start under the limit: %v", out)
			}
		}
	}
}

func TestOneChangeToAFileAtATime(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "log.md"), "END")
	edit := byName(fileTools(sessionIn(t, dir)))["edit_file"]
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			arguments := args(map[string]any{"path": "log.md", "old_text": "END", "new_text": fmt.Sprintf("line %d\nEND", i)})
			if _, err := edit.Run(t.Context(), json.RawMessage(arguments)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	content, _ := os.ReadFile(filepath.Join(dir, "log.md"))
	if lines := strings.Count(string(content), "line "); lines != 20 {
		t.Errorf("%d of 20 changes survived:\n%s", lines, content)
	}
}

func TestDevelopersChooseTheFoldersToolsCanUse(t *testing.T) {
	base, _ := filepath.EvalSymlinks(t.TempDir())
	projects, private := filepath.Join(base, "projects"), filepath.Join(base, "private")
	write(t, filepath.Join(projects, "app", "main.go"), "package main")
	write(t, filepath.Join(projects, "web", "index.html"), "<p>hi</p>")
	write(t, filepath.Join(private, "diary.txt"), "dear diary")
	diary := args(map[string]any{"path": filepath.Join(private, "diary.txt")})
	web := args(map[string]any{"path": filepath.Join(projects, "web", "index.html")})
	open := func(m *Module, settings string) (map[string]Tool, *Session, error) {
		s, err := m.Open(filepath.Join(projects, "app"), "worker")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		made, err := m.Build("files", settings, s)
		return byName(made), s, err
	}

	files, s, err := open(limited(t), args(map[string]any{"can_only_use": []string{projects}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files["read_file"].Needs(json.RawMessage(diary)); err == nil || !strings.Contains(err.Error(), "can_only_use") {
		t.Errorf("a folder outside can_only_use was read: %v", err)
	}
	if _, err := call(t, files["read_file"], web); err != nil {
		t.Errorf("a folder inside can_only_use could not be read: %v", err)
	}
	if !strings.Contains(s.Describe(), "Folders you can use: "+s.tilde(projects)) {
		t.Errorf("the agent was not told its folders:\n%s", s.Describe())
	}

	files, _, err = open(limited(t), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files["read_file"].Needs(json.RawMessage(web)); err == nil && !inside(homeOf(t), base) {
		t.Error("left out, can_only_use let tools use folders outside the home and starting folders")
	}

	files, _, err = open(limited(t, projects), args(map[string]any{"can_only_use": []string{base}}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := files["read_file"].Needs(json.RawMessage(diary)); err == nil {
		t.Error("a wider can_only_use beat the owner's agents_can_only_use")
	}

	for settings, want := range map[string]string{
		`{"can_only_use":[]}`: "at least one folder",
		args(map[string]any{"can_only_use": []string{filepath.Join(base, "missing")}}): "not a folder",
		args(map[string]any{"can_only_use": []string{private}}):                        "not inside any",
	} {
		if _, _, err := open(limited(t), settings); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", settings, err)
		}
	}
}

// homeOf is the real home folder.
func homeOf(t *testing.T) string {
	home, _ := os.UserHomeDir()
	real, _ := filepath.EvalSymlinks(home)
	return real
}

func TestCommandsAndFileChangesTakeTurns(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the command is written for a Unix shell")
	}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "count"), "0")
	write(t, filepath.Join(dir, "log.md"), "END")
	s := sessionIn(t, dir)
	run := byName(terminalTools(s))["run_command"]
	edit := byName(fileTools(s))["edit_file"]
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			out, err := callApproved(t, run, `{"command":"n=$(cat count); sleep 0.05; echo $((n+1)) > count; cat log.md > copy.md; sleep 0.02; cp copy.md log.md"}`)
			if err != nil || out["exit_code"] != 0.0 {
				t.Errorf("command: %v, %v", out, err)
			}
		}()
		go func() {
			defer wg.Done()
			arguments := args(map[string]any{"path": "log.md", "old_text": "END", "new_text": fmt.Sprintf("line %d\nEND", i)})
			if _, err := edit.Run(t.Context(), json.RawMessage(arguments)); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if content, _ := os.ReadFile(filepath.Join(dir, "count")); strings.TrimSpace(string(content)) != "8" {
		t.Errorf("commands ran at the same time: count = %q, want 8", content)
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "log.md")); strings.Count(string(content), "line ") != 8 {
		t.Errorf("a command overwrote a file tool's change:\n%s", content)
	}
}
