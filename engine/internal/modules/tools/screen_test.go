package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestTheScreenIsCheckedFirst(t *testing.T) {
	if !hasScreen() {
		t.Skip("no screen here")
	}
	s := sessionIn(t, t.TempDir())
	d := &desktop{s: s}
	saved := screenState
	defer func() { screenState = saved }()
	for state, want := range map[string]string{"locked": "unlock", "asleep": "wake the screen"} {
		screenState = func(context.Context, bool) string { return state }
		if err := d.screenReady(context.Background(), true); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", state, err)
		}
	}
	var told []string
	ctx := WithTell(context.Background(), func(m string) { told = append(told, m) })
	screenState = func(context.Context, bool) string { return "not allowed" }
	if err := d.screenReady(ctx, true); err == nil || !strings.Contains(err.Error(), "Screen & System Audio Recording") {
		t.Errorf("not allowed: %v", err)
	}
	if len(told) != 1 || !strings.Contains(told[0], "To allow it") {
		t.Errorf("the person was told %q", told)
	}
	if err := d.screenReady(ctx, true); err == nil || len(told) != 1 {
		t.Errorf("asked twice: %v %q", err, told)
	}
	screenState = func(context.Context, bool) string { return "ok" }
	if err := d.screenReady(context.Background(), false); err != nil {
		t.Error(err)
	}
}

func TestRecordingAsksAndStaysInItsFolders(t *testing.T) {
	s := sessionIn(t, t.TempDir())
	m := NewModule()
	m.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	all, err := m.Build("computer", "", s)
	if err != nil {
		t.Fatal(err)
	}
	rec := byName(all)["record_screen"]
	if !rec.AsksFirst || rec.Touches != "screen" {
		t.Fatalf("record_screen = %+v", rec)
	}
	system := "/etc/demo.mov"
	if runtime.GOOS == "windows" {
		system = filepath.Join(os.Getenv("SystemRoot"), "demo.mov")
	}
	if needs, err := rec.Needs(json.RawMessage(args(map[string]any{"seconds": 3, "save_as": system}))); err == nil && len(needs) == 0 {
		t.Error("recording into a system folder did not ask")
	}
	if os.Getenv("NEXALWARE_TEST_RECORD") == "" {
		return
	}
	out, err := rec.Run(Approved(context.Background()), json.RawMessage(`{"seconds":2,"save_as":"demo.mov"}`))
	if err != nil {
		t.Fatal(err)
	}
	t.Log(out)
}

func TestHelperProgramsInstallOrExplain(t *testing.T) {
	s := sessionIn(t, t.TempDir())
	tool := installTool(s)
	if _, err := tool.Needs(json.RawMessage(`{"program":"curl-evil"}`)); err == nil {
		t.Error("an unknown program was accepted")
	}
	steps := installSteps("ffmpeg", "apt-get")
	if runtime.GOOS == "linux" && (!strings.Contains(steps, "sudo apt-get install -y ffmpeg") || !strings.Contains(steps, "Tell me")) {
		t.Errorf("steps = %q", steps)
	}
	if err := needsProgram("ffmpeg"); !strings.Contains(err.Error(), "install_program") || !strings.Contains(err.Error(), "1.") {
		t.Errorf("missing program = %v", err)
	}
	if runtime.GOOS != "linux" {
		if _, err := tool.Needs(json.RawMessage(`{"program":"bubblewrap"}`)); err == nil {
			t.Error("bubblewrap was offered off Linux")
		}
	}
	if found, _ := findProgram("ffmpeg"); found == "" {
		needs, err := tool.Needs(json.RawMessage(`{"program":"ffmpeg"}`))
		if err != nil || len(needs) != 1 || needs[0].Kind != NeedInstall || !strings.Contains(needs[0].Words, "install ffmpeg") {
			t.Errorf("needs = %+v, %v", needs, err)
		}
	}
}

func TestInstallingForReal(t *testing.T) {
	if os.Getenv("NEXALWARE_TEST_INSTALL") == "" {
		t.Skip("installs software; set NEXALWARE_TEST_INSTALL=1 on a computer you can throw away")
	}
	s := sessionIn(t, t.TempDir())
	var told []string
	ctx := WithTell(Approved(context.Background()), func(m string) { told = append(told, m) })
	out, err := installTool(s).Run(ctx, json.RawMessage(`{"program":"`+os.Getenv("NEXALWARE_TEST_INSTALL")+`"}`))
	t.Logf("%s %v sandbox=%d told=%q", out, err, s.boxed(), told)
	if err != nil {
		t.Fatal(err)
	}
}

func TestWaylandInput(t *testing.T) {
	if os.Getenv("NEXALWARE_TEST_WAYLAND") == "" || !wayland() {
		t.Skip("needs a Wayland desktop; set NEXALWARE_TEST_WAYLAND=1")
	}
	s := sessionIn(t, t.TempDir())
	d := &desktop{s: s}
	ctx := Approved(context.Background())
	for name, run := range map[string]func() (string, error){
		"type_text":  func() (string, error) { return d.typeText(ctx, json.RawMessage(`{"text":"hello"}`)) },
		"press_keys": func() (string, error) { return d.pressKeys(ctx, json.RawMessage(`{"keys":"ctrl+shift+t"}`)) },
		"screenshot": func() (string, error) {
			file := filepath.Join(t.TempDir(), "s.png")
			out, err := capture(ctx, file)
			if err == nil && !fileExists(file) {
				err = os.ErrNotExist
			}
			return out, err
		},
	} {
		out, err := run()
		t.Logf("%s: %s %v", name, out, err)
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if ydotoolReady() == nil {
		s.rememberShot(100, 100, 800, 600)
		if _, err := d.click(ctx, json.RawMessage(`{"x":50,"y":50}`)); err != nil {
			t.Errorf("click: %v", err)
		}
	}
}
