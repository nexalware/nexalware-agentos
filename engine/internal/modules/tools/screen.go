package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

// macScreenReady says whether the Mac's screen can be seen: "locked", "asleep", "not allowed" (and
// macOS is asked to show its question when the first argument is "ask") or "ok".
const macScreenReady = `ObjC.import('CoreGraphics');
ObjC.bindFunction('CGSessionCopyCurrentDictionary', ['id', []]);
ObjC.bindFunction('CGPreflightScreenCaptureAccess', ['bool', []]);
ObjC.bindFunction('CGRequestScreenCaptureAccess', ['bool', []]);
ObjC.bindFunction('CGMainDisplayID', ['unsigned int', []]);
ObjC.bindFunction('CGDisplayIsAsleep', ['bool', ['unsigned int']]);
function run(argv) {
  var d = ObjC.deepUnwrap($.CGSessionCopyCurrentDictionary()) || {};
  if (d.CGSSessionScreenIsLocked) return 'locked';
  if ($.CGDisplayIsAsleep($.CGMainDisplayID())) return 'asleep';
  if (!$.CGPreflightScreenCaptureAccess()) { if (argv[0] === 'ask') $.CGRequestScreenCaptureAccess(); return 'not allowed'; }
  return 'ok';
}`

// screenState says whether the screen can be seen now: "ok", "locked", "asleep" or "not allowed".
var screenState = func(ctx context.Context, ask bool) string {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		mode := "check"
		if ask {
			mode = "ask"
		}
		out, err := exec.CommandContext(ctx, "osascript", "-l", "JavaScript", "-e", macScreenReady, mode).Output()
		if err != nil {
			return "ok"
		}
		return strings.TrimSpace(string(out))
	case "windows":
		out, _ := exec.CommandContext(ctx, "tasklist", "/FI", "IMAGENAME eq LogonUI.exe", "/NH").Output()
		if strings.Contains(strings.ToLower(string(out)), "logonui.exe") {
			return "locked"
		}
	case "linux":
		if id := os.Getenv("XDG_SESSION_ID"); id != "" {
			out, _ := exec.CommandContext(ctx, "loginctl", "show-session", id, "-p", "LockedHint", "--value").Output()
			if strings.TrimSpace(string(out)) == "yes" {
				return "locked"
			}
		}
	}
	return "ok"
}

// screenReady checks that the screen can be seen or used now, and explains to the person and the
// model when it cannot: no screen, a locked or sleeping screen, or no permission on macOS.
func (d *desktop) screenReady(ctx context.Context, capture bool) error {
	if !hasScreen() {
		return errors.New("this computer has no screen the engine can use (it may be a server, or the engine runs over SSH or " +
			"as a service). Tell the person the screen tools only work when the engine runs in their desktop session")
	}
	q := osQuestion{key: "screen", asking: "let " + hostApp() + " record the screen", refused: screenNo, pane: "Privacy_ScreenCapture",
		settings: "System Settings → Privacy & Security → Screen & System Audio Recording, then turn on " + hostApp()}
	if capture {
		if prior := d.s.refusedBefore([]osQuestion{q}); prior != nil {
			return fmt.Errorf("not done: %s", refusedNote(*prior))
		}
	}
	switch screenState(ctx, capture) {
	case "locked":
		return errors.New("the screen is locked, so it would only show the lock screen. Ask the person to unlock their computer " +
			"and tell you when they have, then try again")
	case "asleep":
		return errors.New("the display is asleep, so there is nothing to see. Ask the person to wake the screen (move the mouse " +
			"or press a key) and tell you when it is on, then try again")
	case "not allowed":
		if capture {
			d.s.refuse(ctx, q)
			return errors.New("macOS has not allowed " + hostApp() + " to record the screen, so a picture would show only the " +
				"wallpaper. " + refusedNote(q))
		}
	}
	return nil
}

// recordTool records the screen to a video file in the background, asking every time, and stopTool
// stops a recording sooner.
func (d *desktop) recordTool() Tool {
	f := &filesTool{s: d.s}
	return Tool{Name: "record_screen", Touches: "screen", AsksFirst: true, Changes: true,
		Needs: f.changeNeeds("save_as"), Run: d.record,
		Description: "Starts recording a video of this computer's main screen in the background and saves it as a file, e.g. to show the " +
			"person how something works or to capture a problem. It returns at once, so you and the person carry on while it records; " +
			"it stops by itself after the seconds given, or sooner with stop_recording, including in a later task. The person is asked " +
			"first, every time. It saves .mov on macOS and .mp4 elsewhere. Take screenshots to see the screen yourself; you cannot watch the video.",
		Parameters: `{"type":"object","properties":{"seconds":{"type":"integer","minimum":1,"maximum":3600,` +
			`"description":"The longest it records; up to an hour."},` +
			`"save_as":{"type":"string","minLength":1,"maxLength":4096,"description":"Where to save it, e.g. demo.mov in the starting folder."}},` +
			`"required":["seconds","save_as"],"additionalProperties":false}`}
}

// stopTool stops screen recordings before their time, and says where each video was saved.
func (d *desktop) stopTool() Tool {
	return Tool{Name: "stop_recording", Touches: "screen", Run: d.stopRecording,
		Description: "Stops a screen recording started with record_screen before its time, e.g. when the person says stop, and says " +
			"where the video was saved. With no recording named, stops every recording of yours that is going on.",
		Parameters: `{"type":"object","properties":{"recording":{"type":"string","maxLength":32,` +
			`"description":"The recording's id from record_screen, e.g. rec-1."}},"additionalProperties":false}`}
}

// recordCommand is the program that records the screen for seconds into file, on this computer.
func recordCommand(seconds int, file string) ([]string, error) {
	secs := fmt.Sprint(seconds)
	switch runtime.GOOS {
	case "darwin":
		return []string{"screencapture", "-x", "-v", "-V", secs, file}, nil
	case "windows":
		ffmpeg, err := findProgram("ffmpeg")
		if err != nil {
			return nil, needsProgram("ffmpeg")
		}
		return []string{ffmpeg, "-y", "-loglevel", "error", "-f", "gdigrab", "-framerate", "15", "-t", secs, "-i", "desktop",
			"-pix_fmt", "yuv420p", file}, nil
	}
	if wayland() {
		if _, err := exec.LookPath("wf-recorder"); err == nil && !strings.Contains(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), "gnome") {
			return []string{"wf-recorder", "-y", "-f", file}, nil
		}
		if strings.Contains(strings.ToLower(os.Getenv("XDG_CURRENT_DESKTOP")), "gnome") {
			return nil, errors.New("GNOME on Wayland lets only its own recorder record the screen. Tell the person to press " +
				"Ctrl+Shift+Alt+R to start and again to stop; the video is saved in their Videos folder")
		}
		return nil, needsProgram("wf-recorder")
	}
	if _, err := exec.LookPath("ffmpeg"); err != nil {
		return nil, needsProgram("ffmpeg")
	}
	return []string{"ffmpeg", "-y", "-loglevel", "error", "-f", "x11grab", "-framerate", "15", "-t", secs, "-i", os.Getenv("DISPLAY"),
		"-pix_fmt", "yuv420p", file}, nil
}

// record records the screen into a file the agent may change.
func (d *desktop) record(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Seconds int    `json:"seconds"`
		SaveAs  string `json:"save_as"`
	}
	_ = json.Unmarshal(arguments, &in)
	in.Seconds = min(max(in.Seconds, 1), 300)
	want := ".mp4"
	if runtime.GOOS == "darwin" {
		want = ".mov"
	}
	if ext := filepath.Ext(in.SaveAs); !strings.EqualFold(ext, want) {
		in.SaveAs = strings.TrimSuffix(in.SaveAs, ext) + want
	}
	if err := d.screenReady(ctx, true); err != nil {
		return "", err
	}
	f := &filesTool{s: d.s}
	t, err := f.changeable(ctx, in.SaveAs, NeedChange)
	if err != nil {
		return "", err
	}
	defer t.root.Close()
	if _, err := t.root.Lstat(t.rel); err == nil {
		return "", fmt.Errorf("%s already exists; choose another name", d.s.tilde(t.shown))
	}
	if dir := filepath.Dir(t.rel); dir != "." {
		if err := t.root.MkdirAll(dir, 0o755); err != nil {
			return "", f.plain(t.shown, err)
		}
	}
	args, err := recordingArgs(in.Seconds, t.real)
	if err != nil {
		return "", err
	}
	rec, err := d.s.module.records.start(d.s.agent, t.shown, t.real, in.Seconds, args)
	if err != nil {
		return "", err
	}
	select {
	case <-rec.done:
	case <-time.After(startCheck):
	}
	if !rec.running() {
		if _, err := rec.saved(); err != nil {
			if note := d.s.osRefused(ctx, []osQuestion{{key: "screen", asking: "let " + hostApp() + " record the screen", refused: screenNo,
				pane: "Privacy_ScreenCapture", settings: "System Settings → Privacy & Security → Screen & System Audio Recording, then turn on " +
					hostApp()}}, rec.output.String()); note != "" {
				return "", errors.New(note)
			}
			return "", fmt.Errorf("the screen could not be recorded: %s", err)
		}
	}
	tell(ctx, fmt.Sprintf("Recording your screen in the background for up to %s, saving to %s. Carry on; say stop when you want it to end sooner.",
		inWords(in.Seconds), d.s.tilde(t.shown)))
	return result(map[string]any{"recording": rec.id, "saving_to": d.s.tilde(t.shown), "stops_after_seconds": in.Seconds,
		"note": "It is recording in the background. Carry on with the task or the conversation; use stop_recording with this id to stop it sooner."})
}

// stopRecording stops one recording, or all of the agent's, and says where each video was saved.
func (d *desktop) stopRecording(ctx context.Context, arguments json.RawMessage) (string, error) {
	var in struct {
		Recording string `json:"recording"`
	}
	_ = json.Unmarshal(arguments, &in)
	var chosen []*recording
	for _, rec := range d.s.module.records.of(d.s.agent) {
		if (in.Recording == "" && rec.running()) || rec.id == in.Recording {
			chosen = append(chosen, rec)
		}
	}
	if len(chosen) == 0 {
		if in.Recording != "" {
			return "", fmt.Errorf("there is no recording %s of yours", in.Recording)
		}
		return "", errors.New("no screen recording of yours is going on")
	}
	var stopped []map[string]any
	for _, rec := range chosen {
		rec.stop()
		d.s.module.records.mu.Lock()
		rec.told = true
		d.s.module.records.mu.Unlock()
		item := map[string]any{"recording": rec.id, "seconds": round(rec.ended.Sub(rec.started).Seconds())}
		size, err := rec.saved()
		if err != nil {
			item["error"] = err.Error()
		} else {
			item["saved"], item["size"] = d.s.tilde(rec.shown), size64(size)
			showChange(ctx, Change{Action: "created", Path: d.s.near(rec.shown)})
		}
		stopped = append(stopped, item)
	}
	return result(map[string]any{"stopped": stopped})
}

// inWords writes a number of seconds in words, e.g. "2 minutes".
func inWords(seconds int) string {
	n, unit := seconds, "second"
	switch {
	case seconds%3600 == 0:
		n, unit = seconds/3600, "hour"
	case seconds%60 == 0:
		n, unit = seconds/60, "minute"
	}
	if n != 1 {
		unit += "s"
	}
	return fmt.Sprintf("%d %s", n, unit)
}
