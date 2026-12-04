package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"
)

// osQuestion is a question the operating system may ask the person before a command can go on, such
// as whether the app that started the engine may control another app.
//
// Fields:
//
//	key: What it is about, e.g. "automation:Safari"; a no is remembered under it for the task.
//	asking: What the window asks, in plain words, e.g. "let Terminal control Safari".
//	settings: Where the person can change the answer later.
//	refused: Matches the command's output when the person or the system said no.
//	pane: The part of System Settings where it is turned on, e.g. "Privacy_ScreenCapture".
//	check: When set, confirms the operating system really said no, since other refusals print the same words.
type osQuestion struct {
	key      string
	asking   string
	settings string
	refused  *regexp.Regexp
	pane     string
	check    func() bool
}

// tellKey marks a context that carries a way to tell the person something while a call runs.
type tellKey struct{}

// WithTell returns a context whose calls can tell the person something while they run, such as
// which window of the operating system to answer.
func WithTell(ctx context.Context, tell func(message string)) context.Context {
	return context.WithValue(ctx, tellKey{}, tell)
}

// tell passes a message to the person, when the call's context can.
func tell(ctx context.Context, message string) {
	if f, ok := ctx.Value(tellKey{}).(func(string)); ok && f != nil {
		f(message)
	}
}

// questionWait is how long a command that may make the operating system ask runs before the person
// is told to look for the window.
var questionWait = 3 * time.Second

var (
	toldApp        = regexp.MustCompile(`(?i)(?:tell\s+(?:application|app)\s+\\?"([^"\\]+)\\?"|Application\(\s*\\?["']([^"'\\]+)\\?["']\s*\))`)
	keystrokes     = regexp.MustCompile(`(?i)\b(keystroke|key code|click (button|menu|at)|UI elements)\b`)
	automationNo   = regexp.MustCompile(`(?i)not authori[sz]ed to send apple events|\(-1743\)|errAEEventNotPermitted`)
	accessibleNo   = regexp.MustCompile(`(?i)not allowed (to send keystrokes|assistive access)|\(-25211\)|\(-1719\)|\(1002\)`)
	screenNo       = regexp.MustCompile(`(?i)could not create image from (display|rect)|screen recording`)
	hostAppsByName = map[string]string{
		"com.apple.Terminal": "Terminal", "com.googlecode.iterm2": "iTerm", "com.microsoft.VSCode": "Visual Studio Code",
		"com.todesktop.230313mzl4w4u92": "Cursor", "dev.warp.Warp-Stable": "Warp", "com.mitchellh.ghostty": "Ghostty",
		"net.kovidgoyal.kitty": "kitty", "org.alacritty": "Alacritty", "dev.zed.Zed": "Zed", "com.exafunction.windsurf": "Windsurf",
	}
	hostAppsByTerm = map[string]string{"Apple_Terminal": "Terminal", "iTerm.app": "iTerm", "vscode": "Visual Studio Code",
		"WarpTerminal": "Warp", "ghostty": "Ghostty", "WezTerm": "WezTerm", "Hyper": "Hyper"}
)

// hostApp names the app macOS asks on behalf of: the one the engine was started from.
func hostApp() string {
	if name, ok := hostAppsByName[os.Getenv("__CFBundleIdentifier")]; ok {
		return name
	}
	if name, ok := hostAppsByTerm[os.Getenv("TERM_PROGRAM")]; ok {
		return name
	}
	return "the app that started the engine"
}

// questions lists what the operating system may ask the person before this command can go on.
func questions(line string) []osQuestion {
	if runtime.GOOS != "darwin" {
		return nil
	}
	host := hostApp()
	var found []osQuestion
	scripts := false
	for _, words := range programs(line) {
		switch words[0] {
		case "osascript", "automator", "shortcuts":
			scripts = true
		case "screencapture":
			found = append(found, osQuestion{key: "screen", asking: "let " + host + " record the screen",
				settings: "System Settings → Privacy & Security → Screen & System Audio Recording, then turn on " + host, refused: screenNo, pane: "Privacy_ScreenCapture"})
		}
	}
	if !scripts {
		return found
	}
	for _, m := range toldApp.FindAllStringSubmatch(line, -1) {
		app := strings.TrimSpace(m[1] + m[2])
		if app == "" || slices.ContainsFunc(found, func(q osQuestion) bool { return q.key == "automation:"+app }) {
			continue
		}
		found = append(found, osQuestion{key: "automation:" + app, asking: "let " + host + " control " + app,
			settings: "System Settings → Privacy & Security → Automation → " + host + ", then turn on " + app, refused: automationNo, pane: "Privacy_Automation"})
	}
	if keystrokes.MatchString(line) {
		found = append(found, osQuestion{key: "accessibility", asking: "let " + host + " control this computer (Accessibility)",
			settings: "System Settings → Privacy & Security → Accessibility, then turn on " + host, refused: accessibleNo,
			pane: "Privacy_Accessibility"})
	}
	return found
}

// refusedBefore returns the question of this command the operating system already said no to in
// this task, if any.
func (s *Session) refusedBefore(asked []osQuestion) *osQuestion {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, q := range asked {
		if s.refusedOS[q.key] {
			return &asked[i]
		}
	}
	return nil
}

// osRefused finds the question the operating system said no to in a command's output, remembers it
// for the task, opens the place in System Settings where the person can allow it, tells them how,
// and returns the note for the model.
func (s *Session) osRefused(ctx context.Context, asked []osQuestion, output string) string {
	for _, q := range asked {
		if q.refused.MatchString(output) && (q.check == nil || q.check()) {
			s.refuse(ctx, q)
			return refusedNote(q)
		}
	}
	return ""
}

// refuse remembers a no from the operating system for the task and, the first time, helps the
// person change it.
func (s *Session) refuse(ctx context.Context, q osQuestion) {
	s.mu.Lock()
	first := !s.refusedOS[q.key]
	s.refusedOS[q.key] = true
	s.mu.Unlock()
	if !first {
		return
	}
	opened := openSettings(ctx, q.pane)
	where := "open " + q.settings
	if opened {
		where = "System Settings is now open at the right place: " + strings.TrimPrefix(q.settings, "System Settings → ")
	}
	tell(ctx, fmt.Sprintf("macOS did not let the agent %s. To allow it: %s. If macOS asks you to quit and reopen %s, "+
		"do that, then ask the agent again.", strings.TrimPrefix(q.asking, "let "+hostApp()+" "), where, hostApp()))
}

// openSettings opens a part of System Settings' Privacy & Security on macOS for the person.
var openSettings = openSettingsPane

// openSettingsPane opens a part of System Settings' Privacy & Security on macOS.
func openSettingsPane(ctx context.Context, pane string) bool {
	if runtime.GOOS != "darwin" || pane == "" || !hasScreen() {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	return exec.CommandContext(ctx, "open", "x-apple.systempreferences:com.apple.preference.security?"+pane).Run() == nil
}

// refusedNote tells the model what macOS refused and what the person can do, without trying again.
func refusedNote(q osQuestion) string {
	return fmt.Sprintf("macOS did not allow this: it asked whether to %s, and the answer was no (or it was turned off). "+
		"macOS asks only once, so do not try again in this task. The person was told how to allow it and System Settings "+
		"was opened for them where possible. Tell them in plain words what you could not do, that they can allow it in %s "+
		"(macOS may ask them to quit and reopen the app), and to ask you again once they have.", q.asking, q.settings)
}

// watchQuestions tells the person, once, to answer the operating system's window when a command that
// may cause one is still waiting after questionWait. The returned function ends the watch and
// reports whether the person was asked to answer a window.
func watchQuestions(ctx context.Context, asked []osQuestion) func() bool {
	if len(asked) == 0 {
		return func() bool { return false }
	}
	if !hasScreen() {
		tell(ctx, "This computer has no screen the engine can see, so if macOS asks a question about this command, nobody can answer it.")
		return func() bool { return false }
	}
	done, wait := make(chan struct{}), questionWait
	var told atomic.Bool
	go func() {
		timer := time.NewTimer(wait)
		defer timer.Stop()
		select {
		case <-timer.C:
			asking := make([]string, 0, len(asked))
			for _, q := range asked {
				asking = append(asking, q.asking)
			}
			told.Store(true)
			tell(ctx, "macOS may be asking whether to "+strings.Join(asking, " and ")+
				". If a macOS window is open, please answer it; the agent is waiting.")
		case <-done:
		case <-ctx.Done():
		}
	}()
	return func() bool {
		close(done)
		return told.Load()
	}
}

// answered thanks the person once the window they were asked to answer is done with, when macOS said yes.
func answered(ctx context.Context, told bool, refused string) {
	if told && refused == "" {
		tell(ctx, "Thanks, macOS has its answer. The agent is carrying on.")
	}
}

// installing names what an install command adds and with what, e.g. "ffmpeg" and "Homebrew".
func installing(line string) (what, with string) {
	managers := map[string]string{"brew": "Homebrew", "pip": "pip", "pip3": "pip", "pipx": "pipx", "uv": "uv", "npm": "npm",
		"yarn": "Yarn", "pnpm": "pnpm", "bun": "Bun", "gem": "RubyGems", "cargo": "Cargo", "go": "Go", "apt": "apt",
		"apt-get": "apt", "dnf": "dnf", "yum": "yum", "pacman": "pacman", "zypper": "zypper", "apk": "apk", "winget": "winget",
		"choco": "Chocolatey", "scoop": "Scoop", "port": "MacPorts", "conda": "conda", "mamba": "mamba", "poetry": "Poetry",
		"composer": "Composer", "snap": "Snap", "flatpak": "Flatpak", "npx": "npx", "pnpx": "pnpx", "bunx": "bunx"}
	for _, words := range programs(line) {
		name, rest := words[0], words[1:]
		if (name == "python" || name == "python3") && len(rest) > 2 && rest[0] == "-m" && rest[1] == "pip" {
			name, rest = "pip", rest[2:]
		}
		verbs, ok := installVerb[name]
		if !ok {
			continue
		}
		if len(verbs) > 0 {
			if len(rest) == 0 || !slices.Contains(verbs, strings.ToLower(rest[0])) {
				continue
			}
			rest = rest[1:]
		}
		var packages []string
		for _, w := range rest {
			w = strings.Trim(w, `"'`)
			if w == "" || strings.HasPrefix(w, "-") || strings.ContainsAny(w, "<>|$") {
				continue
			}
			packages = append(packages, filepath.Base(w))
			if len(packages) == 4 || len(verbs) == 0 {
				break
			}
		}
		what = strings.Join(packages, ", ")
		if what == "" {
			what = "the project's packages"
		}
		return what, managers[name]
	}
	return "", ""
}
