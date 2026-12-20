package tools

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// factsFor is how long what the engine learned about this computer is kept before it looks again.
const factsFor = 10 * time.Minute

// knownPrograms are programs worth telling the model about when this computer has them.
var knownPrograms = []string{"git", "gh", "python3", "python", "uv", "node", "npm", "pnpm", "yarn", "bun", "deno", "go", "cargo",
	"rustc", "java", "dotnet", "ruby", "php", "swift", "gcc", "clang", "make", "cmake", "docker", "kubectl", "terraform",
	"ffmpeg", "ffprobe", "magick", "convert", "sips", "pandoc", "pdftotext", "tesseract", "sqlite3", "psql", "mysql", "redis-cli",
	"curl", "wget", "jq", "rg", "fd", "tar", "zip", "unzip", "osascript", "open", "xdg-open", "code", "screencapture", "pbcopy",
	"powershell", "pwsh", "winget"}

// knownInstallers are the ways this computer can install programs and packages.
var knownInstallers = []string{"brew", "port", "apt", "dnf", "yum", "pacman", "zypper", "apk", "snap", "winget", "choco", "scoop",
	"pip3", "pipx", "uv", "npm", "pnpm", "cargo", "go", "gem"}

// facts is what the engine knows about this computer.
type facts struct {
	system, chip, shell string
	programs            []string
	installers          []string
	learned             time.Time
}

var (
	factsMu sync.Mutex
	known   facts
)

// learn finds out about this computer, or returns what it found in the last ten minutes.
func learn() facts {
	factsMu.Lock()
	defer factsMu.Unlock()
	if time.Since(known.learned) < factsFor {
		return known
	}
	f := facts{system: systemName(), chip: chipName(), shell: shellName(), learned: time.Now()}
	for _, p := range knownPrograms {
		if _, err := exec.LookPath(p); err == nil {
			f.programs = append(f.programs, p)
		}
	}
	for _, p := range knownInstallers {
		if _, err := exec.LookPath(p); err == nil {
			f.installers = append(f.installers, p)
		}
	}
	known = f
	return f
}

// systemName is the operating system and its version in words, e.g. "macOS 26.4".
func systemName() string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	switch runtime.GOOS {
	case "darwin":
		if out, err := exec.CommandContext(ctx, "sw_vers", "-productVersion").Output(); err == nil {
			return "macOS " + strings.TrimSpace(string(out))
		}
		return "macOS"
	case "windows":
		if out, err := exec.CommandContext(ctx, "cmd", "/c", "ver").Output(); err == nil {
			return strings.TrimSpace(string(out))
		}
		return "Windows"
	case "linux":
		if data, err := os.ReadFile("/etc/os-release"); err == nil {
			for _, line := range strings.Split(string(data), "\n") {
				if v, ok := strings.CutPrefix(line, "PRETTY_NAME="); ok {
					return "Linux: " + strings.Trim(v, `"`)
				}
			}
		}
		return "Linux"
	}
	return runtime.GOOS
}

// chipName is the processor in words.
func chipName() string {
	switch {
	case runtime.GOOS == "darwin" && runtime.GOARCH == "arm64":
		return "Apple silicon (arm64)"
	case runtime.GOARCH == "amd64":
		return "Intel or AMD (x86-64)"
	}
	return runtime.GOARCH
}

// Today tells the model the date, for agents that do not use this computer. It leaves out the time:
// words that change every minute at the start of a request would make the whole conversation cost full price.
func Today() string {
	now := time.Now()
	zone, offset := now.Zone()
	place := os.Getenv("TZ")
	if place == "" {
		if link, err := os.Readlink("/etc/localtime"); err == nil {
			if _, after, ok := strings.Cut(link, "zoneinfo/"); ok {
				place = after
			}
		}
	}
	if place != "" {
		zone = place + ", " + zone
	}
	return fmt.Sprintf("Today is %s, %s (UTC%+03d:%02d).", now.Format("Monday 2 January 2006"), zone, offset/3600, abs(offset%3600)/60)
}

// Describe tells the model about this computer and the run's starting folder, for the start of every
// run. It never names the person's account: the home folder is written as ~.
func (s *Session) Describe() string {
	f := learn()
	var b strings.Builder
	b.WriteString("About the computer you are running on:\n")
	fmt.Fprintf(&b, "- System: %s on %s; shell: %s\n", f.system, f.chip, f.shell)
	fmt.Fprintf(&b, "- %s For the time, run a command or use a clock tool.\n", Today())
	fmt.Fprintf(&b, "- Starting folder: %s", s.Start())
	if s.free {
		b.WriteString(" (files here may be changed without asking)")
	}
	b.WriteString("\n")
	if folders, limited := s.usable(); limited {
		shown := make([]string, 0, len(folders))
		for _, folder := range folders {
			shown = append(shown, s.tilde(folder))
		}
		fmt.Fprintf(&b, "- Folders you can use: %s, and temporary folders; nothing else\n", strings.Join(shown, ", "))
	}
	if runtime.GOOS == "darwin" {
		fmt.Fprintf(&b, "- macOS keeps the Desktop, Documents and Downloads folders and iCloud Drive private until the person lets %s use them; "+
			"if one cannot be opened, that is macOS, not a rule of yours: tell the person how to allow it\n", hostApp())
	}
	if len(f.programs) > 0 {
		fmt.Fprintf(&b, "- Programs found: %s\n", strings.Join(f.programs, ", "))
	}
	if len(f.installers) > 0 {
		fmt.Fprintf(&b, "- Ways to install software: %s\n", strings.Join(f.installers, ", "))
	}
	if free, ok := freeSpace(s.start); ok {
		fmt.Fprintf(&b, "- Free disk space: %s\n", roughly(free))
	}
	if recordings := s.describeRecordings(); recordings != "" {
		b.WriteString(recordings + "\n")
	}
	b.WriteString("Use commands and paths that suit this system.")
	return b.String()
}

// roughly writes free space in steps of 10 GB, so the words rarely change.
func roughly(free uint64) string {
	const step = 10 << 30
	if free < 2*step {
		return "about " + size(free)
	}
	return "more than " + size(free/step*step)
}

// size writes a number of bytes in words, e.g. "120 GB".
func size(n uint64) string {
	switch {
	case n >= 1<<40:
		return fmt.Sprintf("%.1f TB", float64(n)/(1<<40))
	case n >= 1<<30:
		return fmt.Sprintf("%d GB", n>>30)
	}
	return fmt.Sprintf("%d MB", n>>20)
}

// abs is the absolute value of n.
func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
