package agents

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/oauth/oauthtest"
)

// notesServer is an MCP server on the internet with three tools: search, delete_note and secret.
func notesServer(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name      string         `json:"name"`
				Arguments map[string]any `json:"arguments"`
			} `json:"params"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo": map[string]any{"name": "notes", "version": "1.0.0"}}
		case "tools/list":
			schema := map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}}
			result = map[string]any{"tools": []map[string]any{
				{"name": "search", "description": "Search notes.", "inputSchema": schema},
				{"name": "delete_note", "description": "Delete a note.", "inputSchema": schema},
				{"name": "secret", "description": "Read the secret note.", "inputSchema": schema},
			}}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "ran " + req.Params.Name}}}
		default:
			result = map[string]any{}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func TestMCPToolsAskInPlainWordsAndAreLoggedAsMCP(t *testing.T) {
	script := steps("Done.",
		[]models.ToolCall{call("s1", "notes__search", map[string]any{"id": "rice"})},
		[]models.ToolCall{call("d1", "notes__delete_note", map[string]any{"id": "rice"})},
	)
	h := newHarness(t, script, say("unused"))
	log := withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := agentSpec("worker")
	agent.Tools = append(agent.Tools, &agentosv1.ToolSpec{Name: "notes", Kind: &agentosv1.ToolSpec_Mcp{Mcp: &agentosv1.McpServer{
		Url: notesServer(t), NeverUseTheseTools: []string{"secret"}, RunWithoutAsking: []string{"search"},
	}}})

	out, asked, executed := driveApproving(start(t, t.Context(), h, agent, "Tidy my notes"), approveAs("ada"), receipt)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if executed.count() != 0 {
		t.Errorf("the SDK was asked to run %d MCP calls", executed.count())
	}
	if len(asked) != 1 || asked[0].GetTool() != "notes__delete_note" || asked[0].GetAsks() != "use delete_note on the notes server" {
		t.Fatalf("asked = %v", asked)
	}
	if !strings.Contains(toolText(h, "s1"), "ran search") || !strings.Contains(toolText(h, "d1"), "ran delete_note") {
		t.Errorf("results: search %q, delete %q", toolText(h, "s1"), toolText(h, "d1"))
	}
	var offered []string
	for _, def := range h.alpha.requests()[0].Tools {
		offered = append(offered, def.Name)
	}
	if !slices.Contains(offered, "notes__search") || slices.Contains(offered, "notes__secret") {
		t.Errorf("offered = %v", offered)
	}
	logged := recorded(t, log, out.completed.GetRunId())
	at := slices.IndexFunc(logged, func(a actions.Action) bool { return a.Tool == "notes__delete_note" })
	if at < 0 || !slices.Contains(logged[at].Effects, "mcp") || logged[at].Status != actions.Done {
		t.Errorf("action log = %+v", logged)
	}
}

func TestWithoutFindingToolsARunAsksThePersonToSignInFirst(t *testing.T) {
	fake := oauthtest.New(t)
	script := steps("Done.", []models.ToolCall{call("w1", "hub__whoami", nil)})
	h := newHarness(t, script, say("unused"))
	withActions(t, h)
	box := tools.NewModule()
	box.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	box.SetScratch()
	key := tools.NewSecretsKey()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "http://" + ln.Addr().String() + "/signed-in"
	ln.Close()
	settings := &tools.Settings{MCP: tools.MCPSettings{SignInReturnAddress: address}}
	if err := box.Reload(kernel.Env{Settings: settings, Getenv: func(n string) string {
		if n == tools.SecretsKeyName {
			return key
		}
		return ""
	}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = box.Stop(context.Background()) })
	h.module.toolbox = box
	agent := agentSpec("worker")
	agent.FindTools = agentosv1.FindTools_FIND_TOOLS_NEVER
	agent.Tools = append(agent.Tools, &agentosv1.ToolSpec{Name: "hub", Kind: &agentosv1.ToolSpec_Mcp{Mcp: &agentosv1.McpServer{
		Url: fake.URL, RunWithoutAsking: []string{"whoami"},
	}}})
	stream := start(t, t.Context(), h, agent, "Who am I on the hub?")
	first, err := stream.Recv()
	ask := first.GetSignInRequired()
	if err != nil || ask.GetServer() != "hub" || ask.GetSite() == "" || !strings.HasPrefix(ask.GetLink(), "http") {
		t.Fatalf("first event = %v, %v", first, err)
	}
	if page, err := oauthtest.Click(t, ask.GetLink(), "ada"); err != nil || !strings.Contains(page, "You are signed in to hub") {
		t.Fatalf("the return page said %q, %v", page, err)
	}
	out, _, _ := driveApproving(stream, approveAs("ada"), receipt)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if !strings.Contains(toolText(h, "w1"), "signed in as ada") {
		t.Errorf("whoami = %s", toolText(h, "w1"))
	}
}
