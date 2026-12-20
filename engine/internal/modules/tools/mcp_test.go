package tools

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
)

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_MCP") == "1" || (len(os.Args) > 1 && os.Args[1] == "fake-mcp") {
		fakeMCP()
		return
	}
	os.Exit(m.Run())
}

// tinyPNG is a 3x2 picture.
func tinyPNG() string {
	img := image.NewRGBA(image.Rect(0, 0, 3, 2))
	img.Set(0, 0, color.White)
	var buf bytes.Buffer
	_ = png.Encode(&buf, img)
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// fakeMCP is a small MCP server program: echo, fail, picture, env, pid and folder.
func fakeMCP() {
	in := bufio.NewScanner(os.Stdin)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		var m struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string          `json:"name"`
				Arguments json.RawMessage `json:"arguments"`
			} `json:"params"`
		}
		if json.Unmarshal(in.Bytes(), &m) != nil || len(m.ID) == 0 {
			continue
		}
		text := func(t string) map[string]any {
			return map[string]any{"content": []map[string]any{{"type": "text", "text": t}}}
		}
		var result any
		switch m.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{}, "serverInfo": map[string]any{"name": "fake"}}
		case "tools/list":
			var tools []map[string]any
			for _, name := range []string{"echo", "fail", "picture", "env", "pid", "folder", "weird.name/with spaces"} {
				tools = append(tools, map[string]any{"name": name, "description": "The " + name + " tool.",
					"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"text": map[string]any{"type": "string"}}}})
			}
			result = map[string]any{"tools": tools}
		case "tools/call":
			switch m.Params.Name {
			case "echo":
				result = text("you said " + string(m.Params.Arguments))
			case "fail":
				result = map[string]any{"content": []map[string]any{{"type": "text", "text": "issue 7 does not exist"}}, "isError": true}
			case "picture":
				result = map[string]any{"content": []map[string]any{{"type": "image", "data": tinyPNG(), "mimeType": "image/png"},
					{"type": "resource_link", "uri": "file:///tmp/x.txt", "name": "x.txt"}}}
			case "env":
				result = text(os.Getenv("TOKEN") + "|" + os.Getenv("ENGINE_SECRET"))
			case "pid":
				result = text(strconv.Itoa(os.Getpid()))
			case "folder":
				wd, _ := os.Getwd()
				result = text(wd)
			}
		}
		_ = out.Encode(map[string]any{"jsonrpc": "2.0", "id": m.ID, "result": result})
	}
}

// fakeServer is an MCPServer that starts the fake program.
func fakeServer(t *testing.T) MCPServer {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("FAKE_MCP", "1")
	return MCPServer{Name: "fake", StartCommand: []string{exe}, Secrets: map[string]string{"FAKE_MCP": "FAKE_MCP"}}
}

// mcpModule is a toolbox whose .env holds the given variables, closed when the test ends.
func mcpModule(t *testing.T, env map[string]string) (*Module, *Session) {
	t.Helper()
	m := NewModule()
	m.SetDataDir(t.TempDir())
	getenv := func(name string) string {
		if v, ok := env[name]; ok {
			return v
		}
		return os.Getenv(name)
	}
	if err := m.Reload(kernel.Env{Settings: &Settings{}, Getenv: getenv}); err != nil {
		t.Fatal(err)
	}
	s, err := m.Open(t.TempDir(), "worker")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		s.Close()
		m.Stop(context.Background())
	})
	return m, s
}

// mcpTool finds a tool by name.
func mcpTool(t *testing.T, list []Tool, name string) Tool {
	t.Helper()
	i := slices.IndexFunc(list, func(x Tool) bool { return x.Name == name })
	if i < 0 {
		t.Fatalf("no tool %q", name)
	}
	return list[i]
}

func TestAnMCPServersToolsAskFirstUnlessTheDeveloperSaysNot(t *testing.T) {
	m, s := mcpModule(t, nil)
	server := fakeServer(t)
	server.RunWithoutAsking = []string{"echo"}
	made, err := m.BuildMCP(t.Context(), server, s)
	if err != nil {
		t.Fatal(err)
	}
	echo, fail := mcpTool(t, made, "fake__echo"), mcpTool(t, made, "fake__fail")
	if echo.AsksFirst || echo.Changes || !fail.AsksFirst || !fail.Changes || fail.Touches != "mcp" {
		t.Fatalf("echo = %+v, fail = %+v", echo, fail)
	}
	if fail.Asks != "use fail on the fake server" || !strings.Contains(fail.Description, `MCP server "fake"`) {
		t.Fatalf("asks = %q, description = %q", fail.Asks, fail.Description)
	}
	mcpTool(t, made, "fake__weird_name_with_spaces")

	answer, err := echo.Run(t.Context(), json.RawMessage(`{"text":"hi"}`))
	if err != nil || !strings.Contains(answer, `you said {"text":"hi"}`) || !strings.Contains(answer, "the MCP server fake") {
		t.Fatalf("echo = %s, err = %v", answer, err)
	}
	if _, err := fail.Run(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "issue 7 does not exist") {
		t.Fatalf("fail err = %v", err)
	}
}

func TestPicturesFromAServerReachTheModel(t *testing.T) {
	m, s := mcpModule(t, nil)
	made, err := m.BuildMCP(t.Context(), fakeServer(t), s)
	if err != nil {
		t.Fatal(err)
	}
	var shown []Picture
	ctx := WithPictures(t.Context(), func(p Picture) { shown = append(shown, p) })
	answer, err := mcpTool(t, made, "fake__picture").Run(ctx, nil)
	if err != nil || len(shown) != 1 || shown[0].Width != 3 || shown[0].Height != 2 {
		t.Fatalf("answer = %s, shown = %v, err = %v", answer, len(shown), err)
	}
	if !strings.Contains(answer, "shown to you") || !strings.Contains(answer, "file:///tmp/x.txt") {
		t.Fatalf("answer = %s", answer)
	}
}

func TestChoosingToolsByTheServersOwnNames(t *testing.T) {
	m, s := mcpModule(t, nil)
	server := fakeServer(t)
	server.UseOnlyTheseTools = []string{"echo", "fail"}
	server.NeverUseTheseTools = []string{"fail"}
	if _, err := m.BuildMCP(t.Context(), server, s); err == nil || !strings.Contains(err.Error(), "both") {
		t.Fatalf("a tool in both lists: %v", err)
	}
	server.NeverUseTheseTools = nil
	made, err := m.BuildMCP(t.Context(), server, s)
	if err != nil || len(made) != 2 {
		t.Fatalf("made %d, err = %v", len(made), err)
	}
	server = fakeServer(t)
	server.NeverUseTheseTools = []string{"pid", "env"}
	if made, _ := m.BuildMCP(t.Context(), server, s); len(made) != 5 {
		t.Fatalf("never_use_these_tools left %d tools", len(made))
	}
	server.RunWithoutAsking = []string{"ecco"}
	_, err = m.BuildMCP(t.Context(), server, s)
	if err == nil || !strings.Contains(err.Error(), `no tool "ecco"`) || !strings.Contains(err.Error(), "echo, fail") {
		t.Fatalf("a typo: %v", err)
	}
}

func TestAProgramGetsOnlyTheSecretsItWasGiven(t *testing.T) {
	m, s := mcpModule(t, map[string]string{"MY_TOKEN": "t-123"})
	t.Setenv("ENGINE_SECRET", "never-passed")
	server := fakeServer(t)
	server.Secrets["TOKEN"] = "MY_TOKEN"
	made, err := m.BuildMCP(t.Context(), server, s)
	if err != nil {
		t.Fatal(err)
	}
	answer, _ := mcpTool(t, made, "fake__env").Run(t.Context(), nil)
	if !strings.Contains(answer, `t-123|`) || strings.Contains(answer, "never-passed") {
		t.Fatalf("the program saw %s", answer)
	}

	server.Secrets["TOKEN"] = "MISSING_TOKEN"
	if _, err := m.BuildMCP(t.Context(), server, s); err == nil || !strings.Contains(err.Error(), "MISSING_TOKEN=your-key-here") {
		t.Fatalf("a missing key: %v", err)
	}
}

func TestEachUserHasTheirOwnAccountAndConnection(t *testing.T) {
	m, s := mcpModule(t, map[string]string{"MY_TOKEN": "owner-token"})
	server := fakeServer(t)
	server.Secrets["TOKEN"] = "MY_TOKEN"
	server.EachUserHasOwnAccount = true
	s.SetUser("ada", nil)
	if _, err := m.BuildMCP(t.Context(), server, s); err == nil || !strings.Contains(err.Error(), "user_secrets") ||
		!strings.Contains(err.Error(), "set each_user_has_own_account=False") || strings.Contains(err.Error(), "owner-token") {
		t.Fatalf("the owner's key was used for a user: %v", err)
	}
	pidOf := func(user, token string) string {
		s.SetUser(user, map[string]string{"MY_TOKEN": token, "FAKE_MCP": "1"})
		made, err := m.BuildMCP(t.Context(), server, s)
		if err != nil {
			t.Fatal(err)
		}
		env, _ := mcpTool(t, made, "fake__env").Run(t.Context(), nil)
		if !strings.Contains(env, token+"|") {
			t.Fatalf("%s got %s", user, env)
		}
		pid, _ := mcpTool(t, made, "fake__pid").Run(t.Context(), nil)
		return pid
	}
	ada, bo, adaAgain := pidOf("ada", "ada-token"), pidOf("bo", "bo-token"), pidOf("ada", "ada-token")
	if ada == bo || ada != adaAgain {
		t.Fatalf("connections: ada %s, bo %s, ada again %s", ada, bo, adaAgain)
	}
}

func TestAProgramStartsInTheRunsFolderEvenInsideTheHomeFolder(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	project := filepath.Join(home, "project")
	if err := os.Mkdir(project, 0o755); err != nil {
		t.Fatal(err)
	}
	m, _ := mcpModule(t, nil)
	s, err := m.Open(project, "worker")
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	made, err := m.BuildMCP(t.Context(), fakeServer(t), s)
	if err != nil {
		t.Fatal(err)
	}
	got, err := mcpTool(t, made, "fake__folder").Run(t.Context(), nil)
	want := filepath.Join(filepath.Base(filepath.Dir(home)), filepath.Base(home), "project")
	if err != nil || !strings.Contains(strings.ReplaceAll(got, `\\`, `\`), want) {
		t.Errorf("the program ran in %s, %v; want %s", got, err, want)
	}
}

func TestAStoppedProgramStartsAgainOnItsNextUse(t *testing.T) {
	m, s := mcpModule(t, nil)
	made, err := m.BuildMCP(t.Context(), fakeServer(t), s)
	if err != nil {
		t.Fatal(err)
	}
	pid := mcpTool(t, made, "fake__pid")
	first, _ := pid.Run(t.Context(), nil)
	m.pool.mu.Lock()
	for _, c := range m.pool.conns {
		c.close()
	}
	m.pool.mu.Unlock()
	second, err := pid.Run(t.Context(), nil)
	if err != nil || second == first {
		t.Fatalf("first %s, second %s, err %v", first, second, err)
	}
	m.pool.closeIdle(timeFuture())
	if len(m.pool.conns) != 0 {
		t.Fatal("an unused connection was kept")
	}
}

func TestSettingUpAServerWrongIsExplained(t *testing.T) {
	m, s := mcpModule(t, nil)
	cases := map[string]struct {
		server MCPServer
		want   string
	}{
		"neither":         {MCPServer{Name: "x"}, "either start_command"},
		"both":            {MCPServer{Name: "x", StartCommand: []string{"a"}, URL: "https://x"}, "not both"},
		"plain http":      {MCPServer{Name: "x", URL: "http://mcp.example.com"}, "use https"},
		"headers on cmd":  {MCPServer{Name: "x", StartCommand: []string{"a"}, Headers: map[string]string{"A": "b"}}, "headers are for servers"},
		"missing program": {MCPServer{Name: "x", StartCommand: []string{"no-such-program-xyz"}}, "is not installed"},
		"missing npx":     {MCPServer{Name: "x", StartCommand: []string{"/no/such/folder/npx", "pkg"}}, "Node.js is not installed"},
		"long call":       {MCPServer{Name: "x", URL: "https://x", SecondsPerCall: 5000}, "seconds_per_call"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := m.BuildMCP(t.Context(), c.server, s)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestNothingDownloadsUnlessAllowed(t *testing.T) {
	cases := []struct {
		command []string
		allow   bool
		want    string
	}{
		{[]string{"npx", "-y", "@scope/server", "-y", "~/notes"}, false, "npx --no @scope/server -y ~/notes"},
		{[]string{"npx", "@scope/server"}, true, "npx --yes @scope/server"},
		{[]string{"uvx", "mcp-server-git"}, false, "uvx --offline mcp-server-git"},
		{[]string{"uv", "run", "server.py"}, false, "uv run --offline server.py"},
		{[]string{"docker", "run", "-i", "ghcr.io/x/y"}, false, "docker run --pull=never -i ghcr.io/x/y"},
		{[]string{"docker", "run", "--pull=always", "img"}, false, "docker run --pull=always img"},
		{[]string{"my-server", "--stdio"}, false, "my-server --stdio"},
	}
	for _, c := range cases {
		if got := strings.Join(guardDownloads(c.command, c.allow), " "); got != c.want {
			t.Errorf("%v (allow %v) = %q, want %q", c.command, c.allow, got, c.want)
		}
	}
	err := packageMissing("files", []string{"npx", "pkg"}, "npm error npx canceled due to missing packages and no YES option")
	if err == nil || !strings.Contains(err.Error(), "nexalware agentos mcp install -- npx pkg") {
		t.Fatalf("missing package: %v", err)
	}
	if packageMissing("files", []string{"npx", "pkg"}, "some other error") != nil {
		t.Fatal("an unrelated error was read as a missing package")
	}
}

func TestModelToolNamesAreSafeShortAndUnique(t *testing.T) {
	taken := map[string]bool{}
	long := strings.Repeat("x", 80)
	a, b := modelToolName("srv", long+"a", taken), modelToolName("srv", long+"b", taken)
	c, d := modelToolName("srv", "a.b", taken), modelToolName("srv", "a/b", taken)
	for _, name := range []string{a, b, c, d} {
		if len(name) > 64 || unsafeName.MatchString(name) {
			t.Errorf("unsafe name %q", name)
		}
	}
	if a == b || c == d || c != "srv__a_b" {
		t.Errorf("names: %s %s %s %s", a, b, c, d)
	}
}

// timeFuture is an hour from now.
func timeFuture() time.Time {
	return time.Now().Add(time.Hour)
}
