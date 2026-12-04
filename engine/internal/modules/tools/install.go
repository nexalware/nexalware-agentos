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
	"slices"
	"strconv"
	"strings"
	"time"
)

// helperProgram is a program some built-in tools need, and its package name for each installer.
//
// Fields:
//
//	run: The command it adds, used to check that it is installed.
//	why: What it is for, in plain words for the person.
//	only: The system it is for, e.g. "linux"; empty for every system.
type helperProgram struct {
	run, why, only string
	packages       map[string]string
}

// helpers are the programs install_program can install; nothing else, so it cannot install anything
// a page or file asked for.
var helpers = map[string]helperProgram{
	"bubblewrap": {run: "bwrap", why: "the sandbox that keeps commands inside their folders", only: "linux",
		packages: linuxSame("bubblewrap")},
	"ffmpeg": {run: "ffmpeg", why: "recording the screen",
		packages: map[string]string{"brew": "ffmpeg", "winget": "Gyan.FFmpeg", "apt-get": "ffmpeg", "dnf": "ffmpeg-free", "pacman": "ffmpeg",
			"zypper": "ffmpeg-7", "apk": "ffmpeg"}},
	"poppler": {run: "pdftotext", why: "reading PDF files",
		packages: map[string]string{"brew": "poppler", "apt-get": "poppler-utils", "dnf": "poppler-utils", "pacman": "poppler",
			"zypper": "poppler-tools", "apk": "poppler-utils"}},
	"xdotool": {run: "xdotool", why: "using the mouse and keyboard on an X11 desktop", only: "linux", packages: linuxSame("xdotool")},
	"ydotool": {run: "ydotool", why: "using the mouse and keyboard on a Wayland desktop", only: "linux", packages: linuxSame("ydotool")},
	"wtype":   {run: "wtype", why: "typing on a Wayland desktop", only: "linux", packages: linuxSame("wtype")},
	"grim":    {run: "grim", why: "screenshots on a Wayland desktop", only: "linux", packages: linuxSame("grim")},
	"wf-recorder": {run: "wf-recorder", why: "recording the screen on a Wayland desktop", only: "linux",
		packages: linuxSame("wf-recorder")},
	"scrot":        {run: "scrot", why: "screenshots on an X11 desktop", only: "linux", packages: linuxSame("scrot")},
	"wl-clipboard": {run: "wl-copy", why: "using the clipboard on a Wayland desktop", only: "linux", packages: linuxSame("wl-clipboard")},
	"xclip":        {run: "xclip", why: "using the clipboard on an X11 desktop", only: "linux", packages: linuxSame("xclip")},
	"libnotify": {run: "notify-send", why: "showing notifications", only: "linux",
		packages: map[string]string{"apt-get": "libnotify-bin", "dnf": "libnotify", "pacman": "libnotify", "zypper": "libnotify-tools",
			"apk": "libnotify"}},
}

// wayland reports whether the desktop is a Wayland one rather than X11.
func wayland() bool {
	return os.Getenv("WAYLAND_DISPLAY") != "" || os.Getenv("XDG_SESSION_TYPE") == "wayland"
}

// either is the helper program for this desktop: the Wayland one or the X11 one.
func either(onWayland, onX11 string) string {
	if wayland() {
		return onWayland
	}
	return onX11
}

// linuxSame is a package with the same name in every Linux installer.
func linuxSame(name string) map[string]string {
	return map[string]string{"apt-get": name, "dnf": name, "pacman": name, "zypper": name, "apk": name}
}

// installers are how each installer installs a package without asking questions.
var installers = map[string][]string{
	"brew": {"brew", "install"}, "winget": {"winget", "install", "--exact", "--silent", "--accept-source-agreements",
		"--accept-package-agreements", "--id"},
	"apt-get": {"apt-get", "install", "-y"}, "dnf": {"dnf", "install", "-y"}, "pacman": {"pacman", "-S", "--noconfirm", "--needed"},
	"zypper": {"zypper", "--non-interactive", "install"}, "apk": {"apk", "add"},
}

// installer finds this computer's installer, in order of preference.
func installer() string {
	order := map[string][]string{"darwin": {"brew"}, "windows": {"winget"}}[runtime.GOOS]
	if order == nil {
		order = []string{"apt-get", "dnf", "pacman", "zypper", "apk"}
	}
	for _, name := range order {
		if _, err := exec.LookPath(name); err == nil {
			return name
		}
	}
	return ""
}

// needsProgram is the error a tool gives when a helper program is missing, telling the model what
// to do.
func needsProgram(name string) error {
	h := helpers[name]
	return fmt.Errorf("this needs %s (for %s), which is not on this computer. Ask the person whether you may install it, "+
		"then use install_program with \"%s\". If they would rather do it themselves, give them these steps: %s",
		name, h.why, name, installSteps(name, installer()))
}

// installSteps tells the person, step by step, how to install a helper program themselves.
func installSteps(name, using string) string {
	h := helpers[name]
	pkg := h.packages[using]
	switch {
	case runtime.GOOS == "darwin" && using == "":
		return "1. Install Homebrew: open https://brew.sh and follow the one line it shows (it asks for your Mac password; nothing " +
			"shows while you type it). 2. Open the Terminal app, type: brew install " + h.packages["brew"] + " and press Enter. " +
			"3. Tell me when it has finished."
	case runtime.GOOS == "windows" && (using == "" || pkg == ""):
		return "1. Download it from its official website. 2. Run the installer and click Yes if Windows asks. 3. Tell me when it " +
			"has finished."
	case using == "" || pkg == "":
		return "1. Open your system's software app (such as Software or Discover). 2. Search for " + name + " and install it. " +
			"3. Tell me when it has finished."
	}
	line := strings.Join(append(slices.Clone(installers[using]), pkg), " ")
	switch runtime.GOOS {
	case "darwin":
		return "1. Open the Terminal app. 2. Type: " + line + " and press Enter. 3. Tell me when it has finished."
	case "windows":
		return "1. Open PowerShell from the Start menu. 2. Type: " + line + " and press Enter; click Yes if Windows asks. " +
			"3. Tell me when it has finished."
	}
	return "1. Open a terminal (search for Terminal in your apps). 2. Type: sudo " + line + " and press Enter. " +
		"3. Type your password when asked (nothing shows while you type) and press Enter. 4. Tell me when it has finished."
}

// installTool makes install_program, which installs the helper programs the built-in tools need.
func installTool(s *Session) Tool {
	names := make([]string, 0, len(helpers))
	for name, h := range helpers {
		if h.only == "" || h.only == runtime.GOOS {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	schema, _ := json.Marshal(map[string]any{"type": "object", "required": []string{"program"}, "additionalProperties": false,
		"properties": map[string]any{"program": map[string]any{"type": "string", "enum": names}}})
	return Tool{Name: "install_program", Touches: "commands", Changes: true, Timeout: 15 * time.Minute,
		Run: func(ctx context.Context, arguments json.RawMessage) (string, error) {
			return installProgram(ctx, s, arg(arguments, "program"))
		},
		Needs: func(arguments json.RawMessage) ([]Need, error) {
			name := arg(arguments, "program")
			h, ok := helpers[name]
			if !ok || (h.only != "" && h.only != runtime.GOOS) {
				return nil, fmt.Errorf("install_program installs only %s", strings.Join(names, ", "))
			}
			if _, err := findProgram(h.run); err == nil {
				switch {
				case name == "bubblewrap" && !bwrapWorks() && userNamespacesLimited():
					return []Need{{Kind: NeedInstall, Words: "allow bubblewrap to make sandboxes on this Linux; your computer will ask for your password in its own window"}}, nil
				case name == "ydotool" && ydotoolReady() != nil:
					return []Need{{Kind: NeedInstall, Words: "start ydotool's helper, so the agent can use the mouse and keyboard; your computer will ask for your password in its own window"}}, nil
				}
				return nil, nil
			}
			words := "install " + name + " (" + h.why + ")"
			if using := installer(); using != "" {
				words += " with " + strings.TrimSuffix(using, "-get")
			}
			if runtime.GOOS == "linux" && os.Geteuid() != 0 {
				words += "; your computer will ask for your password in its own window"
			}
			return []Need{{Kind: NeedInstall, Words: words}}, nil
		},
		Description: "Installs a program that other tools need, such as bubblewrap (the Linux sandbox for commands), ffmpeg " +
			"(screen recordings) or xdotool (mouse and keyboard on Linux). The person is asked first, and the computer asks for " +
			"their password in its own window when it needs it; you never see it. If it cannot install, it returns steps to " +
			"give the person: give them exactly, ask them to tell you when they are done, then call it again to check.",
		Parameters: string(schema),
	}
}

// installProgram installs one helper program, checks it works, and turns the sandbox on when it is
// bubblewrap.
func installProgram(ctx context.Context, s *Session, name string) (string, error) {
	h, ok := helpers[name]
	if !ok {
		return "", errors.New("that program is not one install_program installs")
	}
	if _, err := findProgram(h.run); err == nil {
		return installed(ctx, s, name, "already installed")
	}
	using := installer()
	pkg := h.packages[using]
	if using == "" || pkg == "" {
		return result(map[string]any{"installed": false, "reason": "no installer this tool can use was found",
			"steps_for_the_person": installSteps(name, using)})
	}
	args := append(slices.Clone(installers[using]), pkg)
	if runtime.GOOS == "linux" && os.Geteuid() != 0 {
		if _, err := exec.LookPath("pkexec"); err != nil || !hasScreen() {
			return result(map[string]any{"installed": false, "reason": "installing needs the person's password, and this computer " +
				"has no password window the engine can show", "steps_for_the_person": installSteps(name, using)})
		}
		args = append([]string{"pkexec"}, args...)
		tell(ctx, "To install "+name+" ("+h.why+"), your computer is asking for your password in its own window. "+
			"Type it there: the agent never sees it.")
	}
	if runtime.GOOS == "windows" {
		tell(ctx, "Installing "+name+" ("+h.why+"). If Windows asks whether to allow it, click Yes.")
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	showChange(ctx, Change{Action: "ran", Path: strings.Join(args, " ")})
	cmd := exec.CommandContext(ctx, args[0], args[1:]...)
	cmd.Env = append(os.Environ(), "DEBIAN_FRONTEND=noninteractive", "HOMEBREW_NO_AUTO_UPDATE=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		reason := clip(strings.TrimSpace(string(out)), 400)
		if strings.Contains(string(out), "dismissed") || strings.Contains(string(out), "Not authorized") || installExit(err) == 126 {
			reason = "the password window was closed or the password was not accepted"
		}
		return result(map[string]any{"installed": false, "reason": reason, "steps_for_the_person": installSteps(name, using)})
	}
	if _, err := findProgram(h.run); err != nil {
		return result(map[string]any{"installed": false, "reason": "the installer finished but " + h.run + " cannot be found",
			"steps_for_the_person": installSteps(name, using)})
	}
	return installed(ctx, s, name, "installed")
}

// installed reports a helper program ready, turning the sandbox on for bubblewrap, or saying what is
// still needed when it does not work yet.
func installed(ctx context.Context, s *Session, name, how string) (string, error) {
	if name == "ydotool" && ydotoolReady() != nil {
		return startYdotool(ctx, how)
	}
	if name != "bubblewrap" {
		return result(map[string]any{"installed": true, "note": name + " is " + how + " and ready."})
	}
	if bwrapWorks() {
		s.sandboxFound(bubblewrap)
		return result(map[string]any{"installed": true, "note": "bubblewrap is " + how + " and works: from now on commands run in " +
			"the sandbox, so they ask less often."})
	}
	if !userNamespacesLimited() {
		return result(map[string]any{"installed": true, "sandbox_works": false, "note": "bubblewrap is installed but cannot " +
			"start a sandbox on this computer (it may be inside a container). Commands keep asking first; the work can go on."})
	}
	if _, err := exec.LookPath("pkexec"); err != nil || !hasScreen() || os.Geteuid() == 0 {
		return result(map[string]any{"installed": true, "sandbox_works": false, "note": "this Linux (e.g. Ubuntu 24.04 or later) " +
			"stops bubblewrap from starting a sandbox until it is allowed.", "steps_for_the_person": appArmorSteps})
	}
	tell(ctx, "This Linux stops sandboxes until they are allowed. To allow bubblewrap, your computer is asking for your password "+
		"in its own window. Type it there: the agent never sees it.")
	fix := exec.CommandContext(ctx, "pkexec", "sh", "-c", "printf '%s' \"$1\" > /etc/apparmor.d/nexalware-bwrap && apparmor_parser -r "+
		"/etc/apparmor.d/nexalware-bwrap", "sh", appArmorProfile)
	if out, err := fix.CombinedOutput(); err != nil || !bwrapWorks() {
		return result(map[string]any{"installed": true, "sandbox_works": false, "reason": clip(strings.TrimSpace(string(out)), 300),
			"steps_for_the_person": appArmorSteps})
	}
	s.sandboxFound(bubblewrap)
	return result(map[string]any{"installed": true, "note": "bubblewrap is " + how + " and now allowed: from now on commands run " +
		"in the sandbox, so they ask less often."})
}

// userNamespacesLimited reports whether AppArmor stops programs like bubblewrap from making sandboxes.
func userNamespacesLimited() bool {
	data, err := os.ReadFile("/proc/sys/kernel/apparmor_restrict_unprivileged_userns")
	return err == nil && strings.TrimSpace(string(data)) == "1"
}

// appArmorProfile lets bubblewrap make sandboxes on Linux that limit it, as Ubuntu documents for apps
// that need it.
const appArmorProfile = "abi <abi/4.0>,\ninclude <tunables/global>\nprofile nexalware-bwrap /usr/bin/bwrap flags=(unconfined) {\n" +
	"  userns,\n}\n"

// appArmorSteps tell the person how to allow bubblewrap themselves.
const appArmorSteps = "1. Open a terminal. 2. Type this and press Enter: printf 'abi <abi/4.0>,\\ninclude <tunables/global>\\n" +
	"profile nexalware-bwrap /usr/bin/bwrap flags=(unconfined) {\\n  userns,\\n}\\n' | sudo tee /etc/apparmor.d/nexalware-bwrap " +
	"3. Type your password when asked (nothing shows while you type) and press Enter. 4. Type: sudo apparmor_parser -r " +
	"/etc/apparmor.d/nexalware-bwrap and press Enter. 5. Tell me when it is done."

// installExit is a finished installer's exit code, or -1.
func installExit(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	return -1
}

// findProgram finds a program on the PATH or, on Windows, where winget puts the programs it
// installs, so a program installed during the run is found before the engine restarts.
func findProgram(name string) (string, error) {
	path, err := exec.LookPath(name)
	if err == nil || runtime.GOOS != "windows" {
		return path, err
	}
	linked := filepath.Join(os.Getenv("LOCALAPPDATA"), "Microsoft", "WinGet", "Links", name+".exe")
	if _, statErr := os.Stat(linked); statErr == nil {
		return linked, nil
	}
	return "", err
}

// startYdotool lets ydotool use the keyboard and mouse, which needs an administrator, with the person's
// password: it starts the helper of ydotool 1, or opens /dev/uinput to this user for the old ydotool.
func startYdotool(ctx context.Context, how string) (string, error) {
	if _, err := exec.LookPath("pkexec"); err != nil || !hasScreen() {
		steps := ydotoolSteps
		if ydotoolOld() {
			steps = uinputSteps
		}
		return result(map[string]any{"installed": true, "ready": false, "note": "ydotool is " + how + ", but it must be allowed to use the " +
			"keyboard and mouse.", "steps_for_the_person": steps})
	}
	tell(ctx, "To let the agent use the mouse and keyboard, your computer is asking for your password in its own window. "+
		"Type it there: the agent never sees it.")
	owner := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid())
	script, steps := "ydotoold --socket-path=/tmp/.ydotool_socket --socket-own=\"$1\" >/dev/null 2>&1 &", ydotoolSteps
	if ydotoolOld() {
		script, steps = "setfacl -m u:\"${1%%:*}\":rw /dev/uinput 2>/dev/null || chown \"${1%%:*}\" /dev/uinput", uinputSteps
	}
	start := exec.CommandContext(ctx, "pkexec", "sh", "-c", script, "sh", owner)
	if out, err := start.CombinedOutput(); err != nil {
		return result(map[string]any{"installed": true, "ready": false, "reason": clip(strings.TrimSpace(string(out)), 300),
			"steps_for_the_person": steps})
	}
	for range 30 {
		if ydotoolReady() == nil {
			return result(map[string]any{"installed": true, "ready": true, "note": "ydotool is " + how + " and may use the keyboard and mouse until " +
				"the computer restarts."})
		}
		time.Sleep(100 * time.Millisecond)
	}
	return result(map[string]any{"installed": true, "ready": false, "reason": "it is still not allowed", "steps_for_the_person": steps})
}
