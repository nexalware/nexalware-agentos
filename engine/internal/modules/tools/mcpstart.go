package tools

import (
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
)

// starter is a program that starts MCP servers, such as npx, with how to install it.
//
// Fields:
//
//	needs: What the person installs, in plain words.
//	mac, windows, linux: How to install it on each system.
//	missing: Words in its error output that mean the server's package is not downloaded.
type starter struct {
	needs   string
	mac     string
	windows string
	linux   string
	missing []string
}

var (
	node = starter{needs: "Node.js", mac: "brew install node   (or download the LTS version from https://nodejs.org)",
		windows: "winget install OpenJS.NodeJS.LTS   (or download the LTS version from https://nodejs.org)",
		linux:   "download the LTS version from https://nodejs.org, or install nodejs and npm with your package manager",
		missing: []string{"canceled due to missing packages", "could not determine executable", "npm error 404"}}
	uv = starter{needs: "uv", mac: "brew install uv", windows: "winget install astral-sh.uv",
		linux:   "curl -LsSf https://astral.sh/uv/install.sh | sh   (from https://docs.astral.sh/uv)",
		missing: []string{"offline", "network connectivity is disabled", "No solution found"}}
	docker = starter{needs: "Docker", mac: "install Docker Desktop from https://www.docker.com/products/docker-desktop",
		windows: "install Docker Desktop from https://www.docker.com/products/docker-desktop",
		linux:   "install Docker Engine: https://docs.docker.com/engine/install",
		missing: []string{"No such image", "pull access denied", "Unable to find image"}}
	python = starter{needs: "Python", mac: "brew install python", windows: "winget install Python.Python.3.13",
		linux: "install python3 with your package manager"}
)

// starters are the programs that commonly start MCP servers, by name.
var starters = map[string]starter{"npx": node, "node": node, "npm": node, "uvx": uv, "uv": uv, "docker": docker,
	"python": python, "python3": python, "py": python}

// starterOf returns the starter a command begins with, by its program's name.
func starterOf(command []string) (string, starter, bool) {
	name := strings.ToLower(filepath.Base(command[0]))
	for _, ext := range []string{".exe", ".cmd", ".bat"} {
		name = strings.TrimSuffix(name, ext)
	}
	s, ok := starters[name]
	return name, s, ok
}

// guardDownloads changes a start command so it never downloads: npx refuses, uvx works offline and
// docker never pulls; with allow, npx is told yes so it does not wait for a question nobody sees.
func guardDownloads(command []string, allow bool) []string {
	name, _, _ := starterOf(command)
	out := slices.Clone(command)
	insert := func(at int, flag string) {
		out = slices.Insert(out, at, flag)
	}
	switch name {
	case "npx":
		out = []string{command[0]}
		if allow {
			out = append(out, "--yes")
		} else {
			out = append(out, "--no")
		}
		own := true
		for _, a := range command[1:] {
			if own && !strings.HasPrefix(a, "-") {
				own = false
			}
			if own && (a == "-y" || a == "--yes" || a == "--no" || a == "--no-install") {
				continue
			}
			out = append(out, a)
		}
	case "uvx":
		if !allow && !slices.Contains(command, "--offline") {
			insert(1, "--offline")
		}
	case "uv":
		if !allow && len(command) > 1 && command[1] == "run" && !slices.Contains(command, "--offline") {
			insert(2, "--offline")
		}
	case "docker":
		if !allow && len(command) > 1 && command[1] == "run" && !slices.ContainsFunc(command, func(a string) bool {
			return strings.HasPrefix(a, "--pull")
		}) {
			insert(2, "--pull=never")
		}
	}
	return out
}

// installStep is how to install a starter on this computer.
func installStep(s starter) string {
	switch runtime.GOOS {
	case "darwin":
		return s.mac
	case "windows":
		return s.windows
	}
	return s.linux
}

// starterMissing explains, with steps, that the program a start command needs is not installed.
func starterMissing(server string, command []string) error {
	name, s, known := starterOf(command)
	if !known {
		return fmt.Errorf("the %q server can't start: the program %q is not installed, or not on PATH.\n\n"+
			"  1. Install it as the server's instructions say\n"+
			"  2. Check it runs: open a new terminal and type %s\n"+
			"  3. Run your program again", server, command[0], command[0])
	}
	return fmt.Errorf("the %q server can't start: %s is not installed (it gives the %s program).\n\n"+
		"  1. Install %s: %s\n"+
		"  2. Close and reopen your terminal, so it finds %s\n"+
		"  3. Run your program again", server, s.needs, name, s.needs, installStep(s), name)
}

// packageMissing reports whether a program's error output says its package is not downloaded, and
// explains how to download it.
func packageMissing(server string, command []string, stderr string) error {
	_, s, known := starterOf(command)
	if !known || !slices.ContainsFunc(s.missing, func(words string) bool { return strings.Contains(stderr, words) }) {
		return nil
	}
	return fmt.Errorf("the %q server isn't downloaded yet, and nothing is downloaded without asking.\n\n"+
		"  1. Run: nexalware agentos mcp install -- %s\n"+
		"     It shows what will be downloaded and asks before downloading.\n"+
		"  2. Run your program again\n\n"+
		"Or let it download by itself with download_if_missing=True", server, strings.Join(command, " "))
}
