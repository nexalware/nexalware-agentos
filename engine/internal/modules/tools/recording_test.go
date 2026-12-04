package tools

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func fakeRecorder(t *testing.T, script string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-in recorder is a shell script")
	}
	was, screenWas, stateWas := recordingArgs, hasScreen, screenState
	recordingArgs = func(_ int, file string) ([]string, error) {
		return []string{"/bin/sh", "-c", script, "recorder", file}, nil
	}
	hasScreen = func() bool { return true }
	screenState = func(context.Context, bool) string { return "ready" }
	t.Cleanup(func() { recordingArgs, hasScreen, screenState = was, screenWas, stateWas })
}

func recorderTools(t *testing.T) (*Session, map[string]Tool) {
	t.Helper()
	s := sessionIn(t, t.TempDir())
	d := &desktop{s: s}
	t.Cleanup(s.module.records.stopAll)
	return s, byName([]Tool{d.recordTool(), d.stopTool()})
}

const savesWhenStopped = `trap 'echo video > "$1"; exit 0' INT; while :; do sleep 0.05; done`

func TestARecordingGoesOnInTheBackgroundUntilStopped(t *testing.T) {
	fakeRecorder(t, savesWhenStopped)
	s, tools := recorderTools(t)
	began := time.Now()

	out, err := tools["record_screen"].Run(Approved(t.Context()), json.RawMessage(`{"seconds":600,"save_as":"demo.mov"}`))

	if err != nil || !strings.Contains(out, `"recording":"rec-1"`) || time.Since(began) > 5*time.Second {
		t.Fatalf("record_screen = %s, %v after %s", out, err, time.Since(began))
	}
	if about := s.Describe(); !strings.Contains(about, "rec-1 is going on in the background") {
		t.Errorf("a later task is not told about the recording: %s", about)
	}
	out, err = tools["stop_recording"].Run(context.Background(), json.RawMessage(`{}`))
	video := "demo.mp4"
	if runtime.GOOS == "darwin" {
		video = "demo.mov"
	}
	if err != nil || !strings.Contains(out, `"saved":"`) || !strings.Contains(out, video) {
		t.Fatalf("stop_recording = %s, %v", out, err)
	}
	if got, _ := os.ReadFile(filepath.Join(s.start, video)); string(got) != "video\n" {
		t.Errorf("the video was not saved: %q", got)
	}
	if strings.Contains(s.Describe(), "rec-1") {
		t.Error("a stopped recording is told again")
	}
	if _, err := tools["stop_recording"].Run(context.Background(), json.RawMessage(`{}`)); err == nil {
		t.Error("stopping with nothing going on did not say so")
	}
}

func TestARecordingStopsByItselfAndIsToldOnce(t *testing.T) {
	fakeRecorder(t, savesWhenStopped)
	s, tools := recorderTools(t)

	if _, err := tools["record_screen"].Run(Approved(t.Context()), json.RawMessage(`{"seconds":1,"save_as":"short.mov"}`)); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for s.module.records.of(s.agent)[0].running() && time.Now().Before(deadline) {
		time.Sleep(50 * time.Millisecond)
	}

	if about := s.Describe(); !strings.Contains(about, "rec-1 has finished and is saved at") {
		t.Errorf("the finished recording was not told: %s", about)
	}
	if strings.Contains(s.Describe(), "rec-1") {
		t.Error("the finished recording was told twice")
	}
}

func TestARecordingThatCannotStartSaysWhy(t *testing.T) {
	fakeRecorder(t, `echo "no screen to record" >&2; exit 1`)
	_, tools := recorderTools(t)

	_, err := tools["record_screen"].Run(Approved(t.Context()), json.RawMessage(`{"seconds":30,"save_as":"x.mov"}`))

	if err == nil || !strings.Contains(err.Error(), "no screen to record") {
		t.Errorf("err = %v", err)
	}
}
