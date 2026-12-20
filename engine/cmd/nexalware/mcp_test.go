package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
)

// inFolder runs the test in a new folder with an mcp.json of two servers.
func inFolder(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	file := `{"mcpServers": {"notes": {"command": "npx", "args": ["notes-server"]}, "github": {"url": "https://example.com/mcp"}}}`
	if err := os.WriteFile(filepath.Join(".", "mcp.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestChoosingServersFromTheFileOrTheCommandLine(t *testing.T) {
	inFolder(t)
	got, err := chooseServers("check", nil, true)
	if err != nil || len(got.servers) != 2 {
		t.Fatalf("every server: %+v, %v", got, err)
	}
	got, err = chooseServers("tools", []string{"notes", "--user", "ada"}, false)
	if err != nil || len(got.servers) != 1 || got.servers[0].Name != "notes" || got.user != "ada" {
		t.Fatalf("by name: %+v, %v", got, err)
	}
	got, err = chooseServers("tools", []string{"--url", "https://e.com/mcp", "--header", "Authorization: Bearer {TOKEN}"}, false)
	if err != nil || got.servers[0].URL != "https://e.com/mcp" || got.servers[0].Headers["Authorization"] != "Bearer {TOKEN}" {
		t.Fatalf("by url: %+v, %v", got, err)
	}
	got, err = chooseServers("tools", []string{"--secret", "TOKEN=MY_TOKEN", "--", "npx", "-y", "pkg", "--flag"}, false)
	if err != nil || strings.Join(got.servers[0].StartCommand, " ") != "npx -y pkg --flag" || got.servers[0].Secrets["TOKEN"] != "MY_TOKEN" {
		t.Fatalf("by command: %+v, %v", got, err)
	}
	for says, args := range map[string][]string{
		"name one":               nil,
		`no server "slack"`:      {"slack"},
		"not both":               {"notes", "--url", "https://e.com"},
		`"Name: value"`:          {"--url", "https://e.com", "--header", "Authorization"},
		"write them in the file": {"--secret", "A=B"},
	} {
		if _, err := chooseServers("tools", args, false); err == nil || !strings.Contains(err.Error(), says) {
			t.Errorf("%v: %v", args, err)
		}
	}
}

func TestToolsAndCheckPrintPlainWords(t *testing.T) {
	inFolder(t)
	saved := inspectServers
	t.Cleanup(func() { inspectServers = saved })
	inspectServers = func(choice mcpChoice) ([]*agentosv1.InspectMcpServerResponse, error) {
		var out []*agentosv1.InspectMcpServerResponse
		for _, s := range choice.servers {
			if s.Name == "github" {
				out = append(out, &agentosv1.InspectMcpServerResponse{Problems: []string{"the \"github\" server needs GITHUB_TOKEN.\n\n  1. Add it to .env"}})
				continue
			}
			out = append(out, &agentosv1.InspectMcpServerResponse{Tools: []*agentosv1.McpTool{
				{Name: "search", ModelName: "notes__search", Description: "Search notes.\nMore.", Offered: true},
				{Name: "delete", Description: "Delete a note.", AsksFirst: true},
			}})
		}
		return out, nil
	}
	var out bytes.Buffer
	if err := mcpTools([]string{"notes"}, &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"has 2 tools", "search  yes", "Search notes.", "notes__<tool>"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("tools output lacks %q:\n%s", want, out.String())
		}
	}
	out.Reset()
	err := mcpCheck(nil, &out)
	var shown shownError
	if !errors.As(err, &shown) || !strings.Contains(out.String(), "✓ notes is ready: agents get 1 of its 2 tools") ||
		!strings.Contains(out.String(), "✗ github:\n  the \"github\" server needs GITHUB_TOKEN.\n\n    1. Add it to .env") {
		t.Errorf("check = %v:\n%s", err, out.String())
	}
}

func TestTheCommandKnowsWhoseAccountToUse(t *testing.T) {
	inFolder(t)
	withKey := []string{"--url", "https://e.com", "--header", "Authorization: Bearer {MY_TOKEN}"}
	signIn := []string{"--url", "https://e.com"}
	for _, c := range []struct {
		args   []string
		user   string
		shared bool
	}{
		{signIn, "me", false},
		{withKey, "me", true},
		{append([]string{"--user", "ada"}, withKey...), "ada", false},
		{append([]string{"--shared"}, signIn...), "me", true},
	} {
		choice, err := chooseServers("check", c.args, true)
		if err != nil {
			t.Fatal(err)
		}
		target := choice.target(choice.servers[0])
		if target.GetUser() != c.user || target.GetServer().GetOneAccountForEveryone() != c.shared {
			t.Errorf("%v: user %q, shared %v", c.args, target.GetUser(), target.GetServer().GetOneAccountForEveryone())
		}
	}
	if _, err := chooseServers("check", append([]string{"--shared", "--user", "ada"}, signIn...), true); err == nil {
		t.Error("--shared with --user was allowed")
	}
}
