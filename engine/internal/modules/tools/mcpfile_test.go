package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadingMCPJSONNeverUsesTypedKeys(t *testing.T) {
	file := filepath.Join(t.TempDir(), "mcp.json")
	write := func(content string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"mcpServers": {
		"github": {"command": "npx", "args": ["-y", "@modelcontextprotocol/server-github"], "env": {"GITHUB_PERSONAL_ACCESS_TOKEN": "ghp_typed"}},
		"remote": {"type": "http", "url": "https://example.com/mcp", "headers": {"Authorization": "Bearer ghp_typed", "X-Api-Key": "abc", "X-Team": "${env:TEAM_KEY}"}},
		"off": {"command": "x", "disabled": true}
	}}`)
	got, err := LoadMCPFile(file)
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	github, remote := got[0], got[1]
	if strings.Join(github.StartCommand, " ") != "npx -y @modelcontextprotocol/server-github" ||
		github.Secrets["GITHUB_PERSONAL_ACCESS_TOKEN"] != "GITHUB_PERSONAL_ACCESS_TOKEN" {
		t.Errorf("github = %+v", github)
	}
	want := map[string]string{"Authorization": "Bearer {REMOTE_TOKEN}", "X-Api-Key": "{X_API_KEY}", "X-Team": "{TEAM_KEY}"}
	for k, v := range want {
		if remote.Headers[k] != v {
			t.Errorf("header %s = %q, want %q", k, remote.Headers[k], v)
		}
	}
	for content, says := range map[string]string{
		`{"mcpServers": {"old": {"type": "sse", "url": "https://e.com/sse"}}}`: "Streamable HTTP",
		`{"mcpServers": {"empty": {}}}`:                                        "needs a command or a url",
		`{"other": {}}`:                                                        `"mcpServers"`,
		`{`:                                                                    "not valid JSON",
	} {
		write(content)
		if _, err := LoadMCPFile(file); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%s: %v", content, err)
		}
	}
	if _, err := LoadMCPFile(filepath.Join(t.TempDir(), "mcp.json")); err == nil || !strings.Contains(err.Error(), "there is no") {
		t.Errorf("a missing file: %v", err)
	}
}

func TestSayingWhatAStartCommandDownloads(t *testing.T) {
	cases := map[string]string{
		"npx -y @modelcontextprotocol/server-filesystem ~/notes":              "the npm package @modelcontextprotocol/server-filesystem",
		"npx -p mcp-pkg@2 mcp-server":                                         "the npm package mcp-pkg@2",
		"uvx --from mcp-server-git==1.0 mcp-server-git":                       "the Python package mcp-server-git==1.0",
		"uvx mcp-server-fetch":                                                "the Python package mcp-server-fetch",
		"docker run -i --rm -e GITHUB_TOKEN ghcr.io/github/github-mcp-server": "the Docker image ghcr.io/github/github-mcp-server",
		"python server.py":                                                    "",
	}
	for command, want := range cases {
		if got, _ := DownloadWhat(strings.Fields(command)); got != want {
			t.Errorf("%s: %q, want %q", command, got, want)
		}
	}
}

func TestInstallStartsTheServerOnceAndExplainsFailures(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	count, err := Install(t.Context(), []string{exe, "fake-mcp"}, t.TempDir())
	if err != nil || count != 7 {
		t.Errorf("installed %d tools, %v", count, err)
	}
	if _, err := Install(t.Context(), []string{"no-such-mcp-starter"}, t.TempDir()); err == nil || !strings.Contains(err.Error(), "  1. ") {
		t.Errorf("a missing program: %v", err)
	}
}
