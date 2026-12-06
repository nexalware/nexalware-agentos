package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"os"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/mcp"
)

// installTime is how long downloading and starting a server once may take.
const installTime = 15 * time.Minute

// mcpFileEntry is one server in an mcp.json file, as Claude Desktop, Cursor and VS Code write it.
//
// Fields:
//
//	Type: "stdio", "http" or the old "sse"; empty means from the other fields.
//	Env, Headers: Only their names are used: values are read from .env, never from the file.
//	Disabled: Leave the server out.
type mcpFileEntry struct {
	Type     string            `json:"type"`
	Command  string            `json:"command"`
	Args     []string          `json:"args"`
	Env      map[string]string `json:"env"`
	URL      string            `json:"url"`
	Headers  map[string]string `json:"headers"`
	Disabled bool              `json:"disabled"`
}

// filePlaceholder matches ${NAME} and ${env:NAME} in an mcp.json header.
var filePlaceholder = regexp.MustCompile(`\$\{(?:env:)?([A-Za-z_][A-Za-z0-9_]*)\}`)

// notNameChars matches what cannot be in the name of a variable in .env.
var notNameChars = regexp.MustCompile(`[^A-Za-z0-9_]`)

// LoadMCPFile reads the servers of an mcp.json file, by name, every tool asking first. Values typed
// into the file's env and headers are never used: each env name is read from .env, ${NAME} in a
// header from .env, "Bearer <typed>" from <SERVER>_TOKEN, and any other typed header value from .env
// under the header's name.
func LoadMCPFile(path string) ([]MCPServer, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("there is no %s file here", path)
	}
	if err != nil {
		return nil, err
	}
	var raw struct {
		MCPServers map[string]mcpFileEntry `json:"mcpServers"`
		Servers    map[string]mcpFileEntry `json:"servers"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	entries := raw.MCPServers
	if entries == nil {
		entries = raw.Servers
	}
	if entries == nil {
		return nil, fmt.Errorf(`%s must have "mcpServers": {"name": {...}}`, path)
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	var out []MCPServer
	for _, name := range names {
		e := entries[name]
		if e.Disabled {
			continue
		}
		server := MCPServer{Name: name}
		switch {
		case e.Type == "sse":
			return nil, fmt.Errorf("%s: %q uses the old SSE transport, which is not supported; ask its makers for its "+
				"Streamable HTTP address (it often ends in /mcp)", path, name)
		case e.URL != "":
			server.URL = e.URL
			server.Headers = map[string]string{}
			for header, value := range e.Headers {
				server.Headers[header] = headerFromFile(name, header, value)
			}
		case e.Command != "":
			server.StartCommand = append([]string{e.Command}, e.Args...)
			server.Secrets = map[string]string{}
			for variable := range e.Env {
				server.Secrets[variable] = variable
			}
		default:
			return nil, fmt.Errorf("%s: %q needs a command or a url", path, name)
		}
		if err := server.check(); err != nil {
			return nil, fmt.Errorf("%s: %q: %w", path, name, err)
		}
		out = append(out, server)
	}
	return out, nil
}

// headerFromFile turns a header of an mcp.json file into one read from .env.
func headerFromFile(server, header, value string) string {
	if filePlaceholder.MatchString(value) {
		return filePlaceholder.ReplaceAllString(value, "{$1}")
	}
	if strings.HasPrefix(strings.ToLower(value), "bearer ") {
		return "Bearer {" + strings.ToUpper(notNameChars.ReplaceAllString(server, "_")) + "_TOKEN}"
	}
	return "{" + strings.ToUpper(notNameChars.ReplaceAllString(header, "_")) + "}"
}

// dockerValueFlags are docker run's flags that take a value, so the image is found after them.
var dockerValueFlags = []string{"-e", "--env", "--env-file", "-v", "--volume", "--mount", "--name", "-p", "--publish",
	"-w", "--workdir", "-u", "--user", "--network", "--entrypoint", "--platform", "-l", "--label", "--cpus", "-m", "--memory"}

// DownloadWhat says what a start command downloads and where from, e.g. the npm package
// "@modelcontextprotocol/server-filesystem" from npmjs.com; empty when it cannot tell.
func DownloadWhat(command []string) (what, from string) {
	if len(command) == 0 {
		return "", ""
	}
	name, _, _ := starterOf(command)
	first := func(args []string, valueFlags ...string) string {
		for i := 0; i < len(args); i++ {
			a := args[i]
			if v, ok := strings.CutPrefix(a, "--from="); ok {
				return v
			}
			if slices.Contains(valueFlags, a) && i+1 < len(args) {
				if a == "--from" || a == "-p" || a == "--package" {
					return args[i+1]
				}
				i++
				continue
			}
			if !strings.HasPrefix(a, "-") {
				return a
			}
		}
		return ""
	}
	switch name {
	case "npx":
		if pkg := first(command[1:], "-p", "--package", "-c", "--call"); pkg != "" {
			return "the npm package " + pkg, "npmjs.com"
		}
	case "uvx":
		if pkg := first(command[1:], "--from", "--with", "--python", "-p", "--index", "--index-url"); pkg != "" {
			return "the Python package " + pkg, "PyPI"
		}
	case "docker":
		if len(command) > 2 && command[1] == "run" {
			if image := first(command[2:], dockerValueFlags...); image != "" {
				return "the Docker image " + image, "its registry (Docker Hub unless the name says otherwise)"
			}
		}
	}
	return "", ""
}

// Install starts a server's program once with downloads allowed, so later starts need no download,
// and returns how many tools it offers. The program gets no secrets: a server that needs a key may
// stop after downloading, which the error explains.
func Install(ctx context.Context, command []string, folder string) (int, error) {
	server := MCPServer{Name: "", StartCommand: command}
	what, _ := DownloadWhat(command)
	server.Name = strings.TrimPrefix(strings.TrimPrefix(strings.TrimPrefix(what, "the npm package "), "the Python package "), "the Docker image ")
	if server.Name == "" {
		server.Name = command[0]
	}
	ctx, cancel := context.WithTimeout(ctx, installTime)
	defer cancel()
	client, err := mcp.Start(ctx, mcp.Program{Command: guardDownloads(expandHome(command), true), Folder: folder}, engineVersion(), slog.New(slog.DiscardHandler))
	if err != nil {
		var started *mcp.StartError
		if errors.As(err, &started) && packageMissing(server.Name, command, started.Stderr) == nil {
			return 0, fmt.Errorf("the server did not start: the download failed, or it needs a key to start. What it said:\n%s",
				clip(strings.TrimSpace(started.Stderr), 2000))
		}
		return 0, programProblem(server, err)
	}
	defer client.Close()
	listed, err := client.ListTools(ctx)
	if err != nil {
		return 0, fmt.Errorf("it was downloaded and started, but did not list its tools: %w", err)
	}
	return len(listed), nil
}
