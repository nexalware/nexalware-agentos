package agents

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

var hostingTools = []struct{ name, description string }{
	{"list_deployments", "List the deployments of a project, newest first, with their state."},
	{"get_deployment", "Get one deployment by its id."},
	{"get_runtime_logs", "Read the runtime logs of a deployment: errors and requests while the site runs."},
	{"get_build_logs", "Read the build logs of a deployment."},
	{"request_rollback", "Roll a project back to an earlier deployment."},
	{"list_domains", "List the domains of a team."},
	{"add_domain", "Add a domain to a project."},
	{"get_domain_config", "Check the DNS configuration of a domain."},
	{"list_projects", "List the projects of a team."},
	{"create_project", "Create a project."},
	{"list_env_vars", "List the environment variables of a project."},
	{"delete_project", "Delete a project for good."},
}

func hostingServer(t *testing.T) string {
	t.Helper()
	return hostingServerWithReaders(t)
}

func hostingServerWithReaders(t *testing.T, readers ...string) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params struct {
				Name string `json:"name"`
			} `json:"params"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if len(req.ID) == 0 {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var result any = map[string]any{}
		switch req.Method {
		case "initialize":
			result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
				"serverInfo":   map[string]any{"name": "shop", "version": "1.0.0"},
				"instructions": "Hosts websites and their deployments. Use the project id from list_projects."}
		case "tools/list":
			schema := map[string]any{"type": "object", "properties": map[string]any{"id": map[string]any{"type": "string"}}}
			var listed []map[string]any
			for _, tool := range hostingTools {
				entry := map[string]any{"name": tool.name, "description": tool.description, "inputSchema": schema}
				if slices.Contains(readers, tool.name) {
					entry["annotations"] = map[string]any{"readOnlyHint": true}
				}
				listed = append(listed, entry)
			}
			result = map[string]any{"tools": listed}
		case "tools/call":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "ran " + req.Params.Name}}}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": result})
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func hostingAgent(t *testing.T, server *agentosv1.McpServer) *agentosv1.AgentSpec {
	t.Helper()
	agent := agentSpec("worker")
	server.Url = hostingServer(t)
	server.NeverUseTheseTools = append(server.NeverUseTheseTools, "delete_project")
	agent.Tools = append(agent.Tools, &agentosv1.ToolSpec{Name: "shop", Kind: &agentosv1.ToolSpec_Mcp{Mcp: server}})
	return agent
}

func offered(req models.Request) []string {
	var names []string
	for _, def := range req.Tools {
		names = append(names, def.Name)
	}
	return names
}

func TestAnAgentStartsWithTheToolsTheMessageNeedsAndFindsTheRest(t *testing.T) {
	script := steps("Rolled back.",
		[]models.ToolCall{call("l1", "shop__get_runtime_logs", map[string]any{"id": "p1"})},
		[]models.ToolCall{call("f1", findToolsName, map[string]any{"what": "roll back to an earlier deployment"})},
		[]models.ToolCall{call("r1", "shop__request_rollback", map[string]any{"id": "p1"})},
	)
	h := newHarness(t, script, say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{About: "hosts this person's websites"})

	out, asked, _ := driveApproving(start(t, t.Context(), h, agent, "My site is down, what do the logs say?"), approveAs("ada"), receipt)
	if out.err != nil {
		t.Fatal(out.err)
	}
	requests := h.alpha.requests()
	first := offered(requests[0])
	if !slices.Contains(first, findToolsName) || !slices.Contains(first, "shop__get_runtime_logs") {
		t.Fatalf("the first step must have find_tools and the log tools, got %v", first)
	}
	if slices.Contains(first, "shop__request_rollback") || slices.Contains(first, "shop__delete_project") {
		t.Fatalf("the first step must not have tools the message did not ask for, got %v", first)
	}
	if len(first) >= len(hostingTools) {
		t.Fatalf("the first step sent %d tools; it must send fewer than the server has", len(first))
	}
	found := toolText(h, "f1")
	if !strings.Contains(found, "shop__request_rollback") || strings.Contains(found, "shop__delete_project") {
		t.Fatalf("find_tools returned %s", found)
	}
	afterSearch := offered(requests[2])
	if afterSearch[len(afterSearch)-1] == findToolsName || !slices.Contains(afterSearch, "shop__request_rollback") {
		t.Fatalf("the found tool must be sent from the next step, got %v", afterSearch)
	}
	if !slices.Equal(afterSearch[:len(first)], first) {
		t.Fatalf("found tools must be added after what was sent before, so caches stay valid: %v then %v", first, afterSearch)
	}
	if len(asked) != 2 || asked[1].GetTool() != "shop__request_rollback" {
		t.Fatalf("a found tool must ask before it runs, as any other: asked %v", asked)
	}
	if !strings.Contains(toolText(h, "r1"), "ran request_rollback") {
		t.Fatalf("rollback = %q", toolText(h, "r1"))
	}
	system := requests[0].Messages[0].Text()
	if !strings.Contains(system, "shop: hosts this person's websites. 11 tools") || !strings.Contains(system, "find_tools") {
		t.Fatalf("the services note is missing or wrong:\n%s", system)
	}
}

func TestTheServicesOwnDescriptionIsUsedWithoutAbout(t *testing.T) {
	h := newHarness(t, say("Hello."), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})

	if out := drive(start(t, t.Context(), h, agent, "Hi"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	req := h.alpha.requests()[0]
	if system := req.Messages[0].Text(); !strings.Contains(system, "shop: Hosts websites and their deployments. 11 tools") {
		t.Fatalf("the note must use the server's own first sentence:\n%s", system)
	}
	if got := offered(req); !slices.Equal(got, []string{findToolsName}) {
		t.Fatalf("a greeting must load no tools, got %v", got)
	}
}

func TestToolsNeverUsedAreNeverFound(t *testing.T) {
	script := steps("Done.", []models.ToolCall{call("f1", findToolsName, map[string]any{"what": "delete project for good"})})
	h := newHarness(t, script, say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})

	if out := drive(start(t, t.Context(), h, agent, "Delete my project"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	for _, req := range h.alpha.requests() {
		if slices.Contains(offered(req), "shop__delete_project") {
			t.Fatalf("a tool in never_use_these_tools was sent: %v", offered(req))
		}
	}
	if strings.Contains(toolText(h, "f1"), "delete_project") {
		t.Fatalf("a tool in never_use_these_tools was found: %s", toolText(h, "f1"))
	}
}

func TestWhenNothingFitsTheServicesAreDescribed(t *testing.T) {
	script := steps("Done.",
		[]models.ToolCall{call("f1", findToolsName, map[string]any{"what": "translate a poem into Yoruba"})},
		[]models.ToolCall{call("f2", findToolsName, map[string]any{"service": "shop"})},
		[]models.ToolCall{call("f3", findToolsName, map[string]any{"what": "logs", "service": "github"})},
	)
	h := newHarness(t, script, say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})

	if out := drive(start(t, t.Context(), h, agent, "Translate my poem"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	var nothing struct {
		Found    []foundTool               `json:"found"`
		Services map[string]serviceSummary `json:"services"`
	}
	if err := json.Unmarshal([]byte(toolText(h, "f1")), &nothing); err != nil {
		t.Fatalf("%v: %s", err, toolText(h, "f1"))
	}
	if len(nothing.Found) != 0 || nothing.Services["shop"].Tools != 11 || len(nothing.Services["shop"].Groups) == 0 {
		t.Fatalf("a search that finds nothing must describe the services: %s", toolText(h, "f1"))
	}
	if !strings.Contains(toolText(h, "f2"), `"shop"`) || !strings.Contains(toolText(h, "f2"), "groups") {
		t.Fatalf("a service alone must be described: %s", toolText(h, "f2"))
	}
	if !strings.Contains(toolText(h, "f3"), `there is no service \"github\"`) && !strings.Contains(toolText(h, "f3"), `there is no service "github"`) {
		t.Fatalf("an unknown service must be named: %s", toolText(h, "f3"))
	}
}

func TestNeverSendsEveryToolAsBefore(t *testing.T) {
	h := newHarness(t, say("Hello."), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})
	agent.FindTools = agentosv1.FindTools_FIND_TOOLS_NEVER

	if out := drive(start(t, t.Context(), h, agent, "Hi"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	req := h.alpha.requests()[0]
	if got := offered(req); len(got) != len(hostingTools)-1 || slices.Contains(got, findToolsName) {
		t.Fatalf("NEVER must send every tool and no find_tools, got %v", got)
	}
	if strings.Contains(req.Messages[0].Text(), "find_tools") {
		t.Fatalf("NEVER must add no services note")
	}
}

func TestWhenThereAreManyKeepsSmallServersWhole(t *testing.T) {
	h := newHarness(t, say("Hello."), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})
	agent.FindTools = agentosv1.FindTools_FIND_TOOLS_WHEN_THERE_ARE_MANY

	if out := drive(start(t, t.Context(), h, agent, "Hi"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	if got := offered(h.alpha.requests()[0]); len(got) != len(hostingTools)-1 {
		t.Fatalf("11 tools are not many; all must be sent, got %v", got)
	}
}

func TestAlwaysShownToolsAreSentFromTheStart(t *testing.T) {
	h := newHarness(t, say("Hello."), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{AlwaysShowTheseTools: []string{"list_projects"}})

	if out := drive(start(t, t.Context(), h, agent, "Hi"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	if got := offered(h.alpha.requests()[0]); !slices.Equal(got, []string{"shop__list_projects", findToolsName}) {
		t.Fatalf("got %v", got)
	}
}

func TestToolsUsedEarlierInTheConversationAreReadyAgain(t *testing.T) {
	h := newHarness(t, steps("The logs show a crash.",
		[]models.ToolCall{call("l1", "shop__get_build_logs", map[string]any{"id": "p1"})}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	withMemory(t, h, memory.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{RunWithoutAsking: []string{"get_build_logs"}})
	agent.Memory = true

	if out := drive(startIn(t, t.Context(), h, agent, "Check my build", "chat-1"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	h.alpha.reply = say("Sure.")
	if out := drive(startIn(t, t.Context(), h, agent, "Thanks, again please", "chat-1"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	requests := h.alpha.requests()
	if got := offered(requests[len(requests)-1]); !slices.Contains(got, "shop__get_build_logs") {
		t.Fatalf("a tool used earlier in the conversation must be ready again, got %v", got)
	}
	if out := drive(startIn(t, t.Context(), h, agent, "Thanks, again please", "chat-2"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	requests = h.alpha.requests()
	if got := offered(requests[len(requests)-1]); slices.Contains(got, "shop__get_build_logs") {
		t.Fatalf("another conversation must not get this one's tools, got %v", got)
	}
}

func TestLaterMessagesSendTheSameToolsInTheSameOrder(t *testing.T) {
	h := newHarness(t, steps("Found them.",
		[]models.ToolCall{call("f1", findToolsName, map[string]any{"what": "roll back to an earlier deployment"})}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	withMemory(t, h, memory.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})
	agent.Memory = true
	ask := func(text string) []string {
		if out := drive(startIn(t, t.Context(), h, agent, text, "chat-1"), nil); out.err != nil {
			t.Fatal(out.err)
		}
		requests := h.alpha.requests()
		return offered(requests[len(requests)-1])
	}

	first := ask("Check my build")
	if !slices.Contains(first, "shop__request_rollback") {
		t.Fatalf("got %v", first)
	}
	h.alpha.reply = say("Sure.")
	for _, text := range []string{"continue", "which env vars and domains are there?"} {
		if got := ask(text); !slices.Equal(got, first) {
			t.Errorf("%q changed the tools from %v to %v", text, first, got)
		}
	}
	if got := ask("which env vars does shop have?"); len(got) <= len(first) || !slices.Equal(got[:len(first)], first) {
		t.Errorf("naming the service must add its tools at the end, got %v", got)
	}
}

func TestAStopAtTheCostLimitKeepsTheLastResult(t *testing.T) {
	h := newHarness(t, steps("Never reached.", []models.ToolCall{call("l1", "shop__get_build_logs", map[string]any{"id": "p1"})}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	withMemory(t, h, memory.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{RunWithoutAsking: []string{"get_build_logs"}})
	agent.Memory = true
	budget := 0.0000001
	agent.Limits = &agentosv1.AgentLimits{MaxCostUsd: &budget}

	if out := drive(startIn(t, t.Context(), h, agent, "Check my build", "chat-1"), nil); reason(out.err) != "limit_exceeded" {
		t.Fatalf("err = %v", out.err)
	}
	h.alpha.reply = say("The build is fine.")
	_ = drive(startIn(t, t.Context(), h, agent, "Continue", "chat-1"), nil)

	requests := h.alpha.requests()
	for _, m := range requests[len(requests)-1].Messages {
		if m.Role == models.RoleTool && strings.Contains(m.Text(), "ran get_build_logs") {
			return
		}
	}
	t.Fatalf("the last tool's result was lost: %+v", requests[len(requests)-1].Messages)
}

func TestYourOwnToolCannotTakeTheFindToolsName(t *testing.T) {
	h := newHarness(t, say("unused"), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})
	agent.Tools = append(agent.Tools, &agentosv1.ToolSpec{Name: findToolsName, Description: "Mine.", ParametersJson: `{"type":"object"}`,
		Kind: &agentosv1.ToolSpec_Function{Function: &agentosv1.FunctionTool{}}})

	out := drive(start(t, t.Context(), h, agent, "Hi"), nil)
	if out.err == nil || !strings.Contains(out.err.Error(), "engine's own tool for finding tools") {
		t.Fatalf("err = %v", out.err)
	}
}
