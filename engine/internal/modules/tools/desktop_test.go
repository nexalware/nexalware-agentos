package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestScreenshotsAreMadeSmallForModels(t *testing.T) {
	var raw bytes.Buffer
	if err := png.Encode(&raw, image.NewRGBA(image.Rect(0, 0, 4000, 2000))); err != nil {
		t.Fatal(err)
	}
	p, err := shrink(raw.Bytes())
	if err != nil || p.Width != maxPictureSide || p.Height != maxPictureSide/2 || p.MediaType != "image/jpeg" {
		t.Fatalf("shrunk = %dx%d %s, %v", p.Width, p.Height, p.MediaType, err)
	}
	if _, err := shrink([]byte("not a picture")); err == nil {
		t.Error("a broken picture was accepted")
	}
	var seen []Picture
	ctx := WithPictures(context.Background(), func(p Picture) { seen = append(seen, p) })
	if !showPicture(ctx, p) || len(seen) != 1 || showPicture(context.Background(), p) {
		t.Error("pictures did not reach the model only where they can")
	}
}

func TestOpenOpensOnlyFilesLinksAndApps(t *testing.T) {
	dir := t.TempDir()
	write(t, filepath.Join(dir, "report.pdf"), "%PDF")
	write(t, filepath.Join(dir, "run.sh"), "echo hi")
	write(t, filepath.Join(dir, ".env"), "KEY=1")
	program := "tool"
	if runtime.GOOS == "windows" {
		program = "tool.exe"
	}
	write(t, filepath.Join(dir, program), "binary")
	_ = os.Chmod(filepath.Join(dir, program), 0o755)
	d := &desktop{s: sessionIn(t, dir)}
	target := func(v map[string]any) ([]string, []Need, error) { return d.target(json.RawMessage(args(v))) }

	for _, ok := range []map[string]any{{"path": "report.pdf"}, {"link": "https://example.com/a?b=1"}, {"link": "mailto:ada@example.com"}} {
		if cmd, _, err := target(ok); err != nil || len(cmd) == 0 {
			t.Errorf("%v: %v, %v", ok, cmd, err)
		}
	}
	for bad, want := range map[string]string{
		args(map[string]any{"link": "javascript:alert(1)"}):               "only http",
		args(map[string]any{"link": "file:///etc/passwd"}):                "only http",
		args(map[string]any{"link": "vscode://open?x"}):                   "only http",
		args(map[string]any{"path": "run.sh"}):                            "program or script",
		args(map[string]any{"path": program}):                             "program or script",
		args(map[string]any{"path": "missing.txt"}):                       "does not exist",
		args(map[string]any{"path": "nexalware.toml"}):                    "belongs to the engine",
		args(map[string]any{"path": "report.pdf", "link": "https://a.b"}): "exactly one",
		`{}`: "exactly one",
		args(map[string]any{"app": "Safari; rm -rf ~"}): "plain name",
	} {
		if _, _, err := d.target(json.RawMessage(bad)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if _, needs, err := target(map[string]any{"path": ".env"}); err != nil || len(needs) != 1 || needs[0].Kind != NeedSecret {
		t.Errorf("opening a secret = %+v, %v", needs, err)
	}
	if runtime.GOOS == "darwin" {
		if cmd, _, err := target(map[string]any{"app": "Visual Studio Code"}); err != nil || strings.Join(cmd, " ") != "open -a Visual Studio Code" {
			t.Errorf("app = %v, %v", cmd, err)
		}
	}
}

func TestDesktopToolsAskWhereTheyShould(t *testing.T) {
	s := sessionIn(t, t.TempDir())
	got := byName(desktopTools(s))
	for name, asks := range map[string]bool{"screenshot": true, "record_screen": true, "read_clipboard": true, "write_clipboard": true, "open": true, "notify": false} {
		tool, ok := got[name]
		if !ok || tool.AsksFirst != asks {
			t.Errorf("%s: present %v, asks first %v", name, ok, tool.AsksFirst)
		}
	}
	d := &desktop{s: s, sent: maxNotifications}
	if _, err := d.notify(context.Background(), json.RawMessage(`{"title":"Done","message":"All tests pass"}`)); err == nil ||
		!strings.Contains(err.Error(), "already sent") {
		t.Errorf("notifications are not capped: %v", err)
	}
	if len(clipboardCommands(true)) == 0 || len(clipboardCommands(false)) == 0 {
		t.Error("no clipboard programs are known here")
	}
	m := NewModule()
	m.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	for _, name := range []string{"screenshot", "clipboard", "open", "notify"} {
		if _, err := m.Build(name, `{"extra":1}`, s); err == nil {
			t.Errorf("%s accepted an unknown setting", name)
		}
	}
	all, err := m.Build("computer", "", s)
	if err != nil || len(byName(all)) != len(all) || byName(all)["screenshot"].Name == "" {
		t.Errorf("computer = %d tools, %v", len(all), err)
	}
}

func TestComputerCanLeaveOutParts(t *testing.T) {
	s := sessionIn(t, t.TempDir())
	m := NewModule()
	m.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	made, err := m.Build("computer", `{"never_use_these_tools":["clipboard","terminal","web_search"],"ask":"everything"}`, s)
	if err != nil {
		t.Fatal(err)
	}
	got := byName(made)
	for _, gone := range []string{"read_clipboard", "write_clipboard", "run_command", "start_command", "web_search"} {
		if _, ok := got[gone]; ok {
			t.Errorf("%s was not left out", gone)
		}
	}
	for _, kept := range []string{"write_file", "screenshot", "web_fetch", "read_site", "clock", "notify"} {
		if _, ok := got[kept]; !ok {
			t.Errorf("%s is missing", kept)
		}
	}
	if !got["write_file"].AsksFirst {
		t.Error("ask was lost when leaving parts out")
	}
	for settings, want := range map[string]string{
		`{"never_use_these_tools":["mouse"]}`:                                      "no part",
		`{"never_use_these_tools":"files"}`:                                        "list of names",
		`{"never_use_these_tools":["` + strings.Join(computerParts, `","`) + `"]}`: "leaves no tools",
	} {
		if _, err := m.Build("computer", settings, s); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", settings, err)
		}
	}
}

func TestMouseAndKeyboardAskAndCheckFirst(t *testing.T) {
	s := sessionIn(t, t.TempDir())
	m := NewModule()
	m.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	made, err := m.Build("mouse_and_keyboard", "", s)
	if err != nil {
		t.Fatal(err)
	}
	got := byName(made)
	for _, name := range []string{"click", "type_text", "press_keys"} {
		if !got[name].AsksFirst || got[name].Touches != "screen" {
			t.Errorf("%s does not ask first", name)
		}
	}
	if all, _ := m.Build("computer", "", s); !byName(all)["click"].AsksFirst {
		t.Error("computer cannot use the mouse")
	}
	if lean, _ := m.Build("computer", `{"never_use_these_tools":["mouse_and_keyboard"]}`, s); byName(lean)["click"].Name != "" {
		t.Error("never_use_these_tools kept the mouse")
	}
	d := &desktop{s: s}
	ctx := context.Background()
	if _, err := d.click(ctx, json.RawMessage(`{"x":5,"y":5}`)); err == nil || !strings.Contains(err.Error(), "screenshot") {
		t.Errorf("clicked without a screenshot: %v", err)
	}
	s.rememberShot(100, 50, 200, 100)
	if _, err := d.click(ctx, json.RawMessage(`{"x":120,"y":5}`)); err == nil || !strings.Contains(err.Error(), "outside") {
		t.Errorf("clicked outside the screenshot: %v", err)
	}
	for _, keys := range []string{"rm -rf", "cmd+", "ctrl+alt+delete+x+y", "hello"} {
		if _, err := d.pressKeys(ctx, json.RawMessage(`{"keys":"`+keys+`"}`)); err == nil || !strings.Contains(err.Error(), "name keys") {
			t.Errorf("%q was taken as keys: %v", keys, err)
		}
	}
	for _, keys := range []string{"enter", "cmd+c", "Ctrl+Shift+T", "f5", "pagedown"} {
		if !keyCombo.MatchString(strings.ToLower(keys)) {
			t.Errorf("%q was refused", keys)
		}
	}
}
