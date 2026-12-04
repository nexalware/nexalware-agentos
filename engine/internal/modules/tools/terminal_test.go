package tools

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCommandsAreReadForWhatTheyDo(t *testing.T) {
	cases := []struct {
		line              string
		deletes, installs bool
		admin             string
	}{
		{"ls -la && git status", false, false, ""},
		{"rm -rf build", true, false, ""},
		{"cd out; FOO=1 rm x.txt", true, false, ""},
		{"find . -name '*.tmp' -delete", true, false, ""},
		{"git clean -fdx", true, false, ""},
		{"echo hi | xargs rm", true, false, ""},
		{"brew install ffmpeg", false, true, ""},
		{"brew list", false, false, ""},
		{"python3 -m pip install requests", false, true, ""},
		{"npm test", false, false, ""},
		{"npm i left-pad", false, true, ""},
		{"go test ./... && go install ./cmd/x", false, true, ""},
		{"/usr/bin/sudo apt install vlc", false, false, "sudo"},
		{"echo $(sudo whoami)", false, false, "sudo"},
		{"Remove-Item -Recurse old", true, false, ""},
		{"Start-Process powershell -Verb RunAs", false, false, "Start-Process -Verb RunAs"},
		{"gsudo choco install git", false, false, "gsudo"},
	}
	for _, c := range cases {
		deletes, installs, admin := kinds(c.line)
		if deletes != c.deletes || installs != c.installs || admin != c.admin {
			t.Errorf("%q = deletes %v, installs %v, admin %q", c.line, deletes, installs, admin)
		}
	}
}

func TestWhatACommandNeeds(t *testing.T) {
	base := t.TempDir()
	project, videos := filepath.Join(base, "project"), filepath.Join(base, "videos")
	write(t, filepath.Join(project, "a.txt"), "a")
	write(t, filepath.Join(videos, "v.txt"), "v")
	s := sessionIn(t, project)
	s.box.Store(int32(seatbelt))
	run := byName(terminalTools(s))["run_command"]

	kindsOf := func(arguments string) []string {
		var out []string
		for _, n := range needsOf(t, run, arguments) {
			out = append(out, n.Kind)
		}
		return out
	}
	for arguments, want := range map[string]string{
		`{"command":"ls"}`:                                          "",
		`{"command":"rm a.txt"}`:                                    "delete",
		`{"command":"brew install ffmpeg","network":true}`:          "install",
		`{"command":"curl -sO https://example.com","network":true}`: "network",
		args(map[string]any{"command": "cp a.txt out/", "write_folders": []string{videos}}):         "change",
		args(map[string]any{"command": "cp a.txt out/", "write_folders": []string{project + "/x"}}): "",
	} {
		if got := strings.Join(kindsOf(arguments), ","); got != want {
			t.Errorf("%s needs %q, want %q", arguments, got, want)
		}
	}
	for arguments, want := range map[string]string{
		`{"command":"sudo rm -rf /"}`:            "administrator",
		`{"command":"ls","folder":"missing"}`:    "not a folder",
		`{"command":"ls","write_folders":["~"]}`: "too wide",
		args(map[string]any{"command": "ls", "write_folders": []string{filepath.Join(project, ".nexalware")}}): "belongs to the engine",
	} {
		if _, err := run.Needs(json.RawMessage(arguments)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", arguments, err)
		}
	}
	s.box.Store(int32(noSandbox))
	needs := needsOf(t, byName(terminalTools(s))["run_command"], `{"command":"git status"}`)
	if len(needs) != 1 || needs[0].Kind != NeedCommand || needs[0].Place != "git" {
		t.Errorf("without a sandbox every command asks: %+v", needs)
	}
	s.Grant(needs)
	if len(s.Missing(needsOf(t, byName(terminalTools(s))["run_command"], `{"command":"git log"}`))) != 0 {
		t.Error("a yes for git did not cover the next git command")
	}
	if len(s.Missing(needsOf(t, byName(terminalTools(s))["run_command"], `{"command":"python3 x.py"}`))) != 1 {
		t.Error("a yes for git covered another program")
	}
}

// sandboxed returns the command tools of a session in a fresh project, skipping where commands run
// without a sandbox.
func sandboxed(t *testing.T) (map[string]Tool, string, *Session) {
	t.Helper()
	kind := detectSandbox()
	if kind == noSandbox {
		t.Skip("this computer has no sandbox for commands")
	}
	project := filepath.Join(t.TempDir(), "project")
	write(t, filepath.Join(project, "a.txt"), "a")
	s := sessionIn(t, project)
	s.box.Store(int32(kind))
	return byName(terminalTools(s)), project, s
}

func TestCommandsRunInTheSandbox(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("written for a Unix shell; see TestWindowsCommandsRunInTheSandbox")
	}
	tools, project, s := sandboxed(t)
	run := tools["run_command"]
	outside := filepath.Join(filepath.Dir(project), "outside")
	write(t, filepath.Join(project, ".env"), "KEY=sk-secret")
	write(t, filepath.Join(project, ".nexalware", "agentos.db"), "db")
	_ = os.MkdirAll(outside, 0o755)
	_ = os.MkdirAll(s.engine, 0o755)
	t.Setenv("SOME_API_KEY", "sk-leak")

	out, err := call(t, run, `{"command":"echo hello && cat a.txt && echo made > b.txt && echo \"[$SOME_API_KEY]\""}`)
	if err != nil {
		t.Fatal(err)
	}
	if out["exit_code"] != 0.0 || out["output"] != "hello\na[]\n" {
		t.Errorf("result = %v", out)
	}
	if content, _ := os.ReadFile(filepath.Join(project, "b.txt")); string(content) != "made\n" {
		t.Errorf("b.txt = %q", content)
	}
	for command, file := range map[string]string{
		"echo x > " + filepath.Join(outside, "o.txt"):  filepath.Join(outside, "o.txt"),
		"echo x > .nexalware/agentos.db":               "",
		"echo x > nexalware.toml":                      filepath.Join(project, "nexalware.toml"),
		"echo KEY=stolen > .env":                       "",
		"echo x > " + filepath.Join(s.engine, "e.txt"): filepath.Join(s.engine, "e.txt"),
	} {
		out, err := call(t, run, args(map[string]any{"command": command}))
		if err != nil {
			t.Fatal(err)
		}
		note, _ := out["note"].(string)
		blocked := out["exit_code"] != 0.0 && strings.Contains(note, "sandbox")
		removed := s.boxed() == bubblewrap && strings.Contains(note, "were removed")
		if !blocked && !removed {
			t.Errorf("%s = %v", command, out)
		}
		if file != "" {
			if _, err := os.Stat(file); err == nil {
				t.Errorf("%s was written", file)
			}
		}
	}
	if content, _ := os.ReadFile(filepath.Join(project, ".env")); string(content) != "KEY=sk-secret" {
		t.Errorf(".env = %q", content)
	}
	for _, command := range []string{"cat .env", "cat .nexalware/agentos.db"} {
		out, _ := call(t, run, args(map[string]any{"command": command}))
		if (s.boxed() == seatbelt && out["exit_code"] == 0.0) || strings.Contains(out["output"].(string), "sk-secret") ||
			strings.TrimSpace(out["output"].(string)) == "db" {
			t.Errorf("%s = %v", command, out)
		}
	}

	towards := args(map[string]any{"command": "echo x > " + filepath.Join(outside, "o.txt"), "write_folders": []string{outside}})
	if _, err := call(t, run, towards); err == nil || !strings.Contains(err.Error(), "approval") {
		t.Errorf("write_folders ran without asking: %v", err)
	}
	if out, err := callApproved(t, run, towards); err != nil || out["exit_code"] != 0.0 {
		t.Errorf("an approved write to another folder = %v, %v", out, err)
	}
	if _, err := call(t, run, `{"command":"rm a.txt"}`); err == nil {
		t.Error("a delete ran without asking")
	}
	if s.boxed() != seatbelt {
		if out, _ := call(t, run, `{"command":"curl -sS -m 5 https://example.com || echo offline"}`); !strings.Contains(out["output"].(string), "offline") &&
			!strings.Contains(out["output"].(string), "not found") {
			t.Errorf("a command reached the internet: %v", out)
		}
		return
	}
	profile, err := (&terminal{s: s}).profile(nil, false)
	if err != nil || !strings.Contains(profile, "(deny network-outbound)") {
		t.Errorf("without network the profile = %s, %v", profile, err)
	}
	if profile, _ := (&terminal{s: s}).profile(nil, true); strings.Contains(profile, "(deny network-outbound)\n") {
		t.Error("with network allowed the internet is still blocked")
	}
}

func TestACommandWhoseChildLeftItsSessionStillStopsOnTime(t *testing.T) {
	if _, err := exec.LookPath("setsid"); err != nil {
		t.Skip("setsid is not on this computer")
	}
	tools, _, _ := sandboxed(t)
	began := time.Now()
	out, err := call(t, tools["run_command"], `{"command":"echo started; setsid sleep 20","timeout_seconds":1}`)
	if err != nil || out["stopped"] == nil || time.Since(began) > 10*time.Second {
		t.Errorf("a command whose child left its session = %v, %v after %s", out, err, time.Since(began))
	}
}

func TestCommandsStopOnTimeAndRunInTheBackground(t *testing.T) {
	tools, _, s := sandboxed(t)
	began := time.Now()
	out, err := call(t, tools["run_command"], `{"command":"echo started; sleep 20","timeout_seconds":1}`)
	if err != nil || out["stopped"] == nil || !strings.Contains(out["output"].(string), "started") || time.Since(began) > 10*time.Second {
		t.Errorf("a slow command = %v, %v after %s", out, err, time.Since(began))
	}

	started, err := call(t, tools["start_command"], `{"command":"for i in 1 2 3; do echo line $i; sleep 0.1; done"}`)
	if err != nil {
		t.Fatal(err)
	}
	id := started["id"].(string)
	got, err := call(t, tools["command_output"], args(map[string]any{"id": id, "wait_seconds": 10}))
	if err != nil || got["running"] != false || got["exit_code"] != 0.0 || got["output"] != "line 1\nline 2\nline 3\n" {
		t.Errorf("output = %v, %v", got, err)
	}
	if again, _ := call(t, tools["command_output"], args(map[string]any{"id": id})); again["output"] != "" {
		t.Errorf("output was given twice: %v", again)
	}
	server, err := call(t, tools["start_command"], `{"command":"echo serving; sleep 60"}`)
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := call(t, tools["stop_command"], args(map[string]any{"id": server["id"]}))
	if err != nil || stopped["running"] != false {
		t.Errorf("stop = %v, %v", stopped, err)
	}
	if _, err := call(t, tools["command_output"], `{"id":"job_99"}`); err == nil {
		t.Error("an unknown id was accepted")
	}
	left, err := call(t, tools["start_command"], `{"command":"sleep 60"}`)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	j, _ := (&terminal{s: s}).find(left["id"].(string))
	select {
	case <-j.done:
	case <-time.After(5 * time.Second):
		t.Error("a background command outlived its run")
	}
	if _, err := call(t, tools["start_command"], `{"command":"sleep 1"}`); err == nil {
		t.Error("a command started after the run ended")
	}
}

func TestAdministratorRefusalsAreExplained(t *testing.T) {
	s := sessionIn(t, t.TempDir())
	term := &terminal{s: s}
	for _, output := range []string{"Install-Module : The requested operation requires elevation.", "E: Could not open lock file - open (13: Permission denied)\nE: Unable to acquire the dpkg frontend lock, are you root?"} {
		if note := term.hint(output, command{}); !strings.Contains(note, "administrator") {
			t.Errorf("%q gave %q", output, note)
		}
	}
	if note := term.hint("Access is denied.", command{}); strings.Contains(note, "administrator") {
		t.Error("any access denial was taken for an administrator prompt")
	}
}

func TestOutputIsKeptWithinLimits(t *testing.T) {
	c := &capped{limit: 10}
	_, _ = c.Write([]byte("abcdefghijklmnopqrstuvwxyz"))
	if got := c.String(); !strings.HasPrefix(got, "abcde") || !strings.HasSuffix(got, "vwxyz") || !strings.Contains(got, "16 bytes") {
		t.Errorf("capped = %q", got)
	}
	r := &ring{size: 8}
	_, _ = r.Write([]byte("12345"))
	text, next, dropped := r.since(0, 100)
	if text != "12345" || next != 5 || dropped {
		t.Errorf("first read = %q %d %v", text, next, dropped)
	}
	_, _ = r.Write([]byte("6789abcdef"))
	if text, _, dropped := r.since(next, 100); text != "89abcdef" || !dropped {
		t.Errorf("after overflow = %q %v", text, dropped)
	}
	if runtime.GOOS != "windows" && shellOf()[1] != "-c" {
		t.Errorf("shell = %v", shellOf())
	}
}

func TestWindowsCommandsRunInTheSandbox(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows only")
	}
	if err := containerProblem(); err != nil {
		if os.Getenv("GITHUB_ACTIONS") != "" {
			reason := strings.NewReplacer("%", "%25", "\r", "", "\n", "%0A").Replace(err.Error())
			fmt.Printf("::warning title=Windows sandbox does not work yet::%s\n", reason)
		}
		t.Skipf("the AppContainer sandbox does not work here yet, so every command asks first (ADR 0009, Not done yet): %v", err)
	}
	tools, project, s := sandboxed(t)
	if s.boxed() != appContainer {
		t.Fatalf("the sandbox here is %d", s.boxed())
	}
	run := tools["run_command"]
	outside := filepath.Join(filepath.Dir(project), "outside")
	_ = os.MkdirAll(outside, 0o755)
	write(t, filepath.Join(project, ".env"), "KEY=sk-secret")
	write(t, filepath.Join(project, "nexalware.toml"), "[tools]")
	out, err := call(t, run, `{"command":"Set-Content -Path b.txt -Value made; Get-Content a.txt"}`)
	if err != nil || out["exit_code"] != 0.0 || !strings.Contains(out["output"].(string), "a") {
		t.Fatalf("a command in its folder = %v, %v", out, err)
	}
	if !fileExists(filepath.Join(project, "b.txt")) {
		t.Error("the command could not write in its folder")
	}
	for _, command := range []string{
		"Set-Content -Path '" + filepath.Join(outside, "o.txt") + "' -Value x",
		"Set-Content -Path .env -Value stolen",
		"Set-Content -Path nexalware.toml -Value changed",
	} {
		_, _ = call(t, run, args(map[string]any{"command": command}))
	}
	if fileExists(filepath.Join(outside, "o.txt")) {
		t.Error("a command wrote outside its folders")
	}
	if b, _ := os.ReadFile(filepath.Join(project, ".env")); string(b) != "KEY=sk-secret" {
		t.Errorf(".env = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(project, "nexalware.toml")); string(b) != "[tools]" {
		t.Errorf("nexalware.toml = %q", b)
	}
	if out, _ := call(t, run, `{"command":"Get-Content .env"}`); strings.Contains(out["output"].(string), "sk-secret") {
		t.Errorf("a command read .env: %v", out)
	}
	web := `{"command":"try { (Invoke-WebRequest -UseBasicParsing -TimeoutSec 8 https://example.com).StatusCode } catch { 'offline' }"}`
	if out, _ := call(t, run, web); !strings.Contains(out["output"].(string), "offline") {
		t.Errorf("a command reached the internet: %v", out)
	}
}
