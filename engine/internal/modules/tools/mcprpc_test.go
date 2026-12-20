package tools

import (
	"slices"
	"strings"
	"testing"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
)

// fakeTarget is the fake program as the SDK sends it.
func fakeTarget(t *testing.T, change func(*agentosv1.McpServer)) *agentosv1.McpTarget {
	t.Helper()
	f := fakeServer(t)
	server := &agentosv1.McpServer{StartCommand: f.StartCommand, Secrets: f.Secrets, OneAccountForEveryone: true}
	if change != nil {
		change(server)
	}
	return &agentosv1.McpTarget{Name: f.Name, Server: server, Folder: t.TempDir()}
}

// reason is the Nexalware AgentOS code of a failed call, and its gRPC code.
func reason(err error) (string, codes.Code) {
	st, _ := status.FromError(err)
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info.GetReason(), st.Code()
		}
	}
	return "", st.Code()
}

func TestInspectingAServerListsEveryToolAndWhatItDoes(t *testing.T) {
	m, _ := mcpModule(t, nil)
	r := &mcpRPC{module: m}
	got, err := r.InspectMcpServer(t.Context(), &agentosv1.InspectMcpServerRequest{Target: fakeTarget(t, func(s *agentosv1.McpServer) {
		s.NeverUseTheseTools = []string{"pid"}
		s.RunWithoutAsking = []string{"echo"}
	})})
	if err != nil || len(got.GetProblems()) != 0 || len(got.GetTools()) != 7 {
		t.Fatalf("got %v, %v", got, err)
	}
	byTool := map[string]*agentosv1.McpTool{}
	for _, tool := range got.GetTools() {
		byTool[tool.GetName()] = tool
	}
	echo, pid, weird := byTool["echo"], byTool["pid"], byTool["weird.name/with spaces"]
	if echo.GetModelName() != "fake__echo" || echo.GetAsksFirst() || !echo.GetOffered() || echo.GetDescription() != "The echo tool." ||
		!strings.Contains(echo.GetParametersJson(), `"text"`) {
		t.Errorf("echo = %v", echo)
	}
	if pid.GetOffered() || pid.GetModelName() != "" || !pid.GetAsksFirst() {
		t.Errorf("pid = %v", pid)
	}
	if weird.GetModelName() != "fake__weird_name_with_spaces" {
		t.Errorf("weird = %v", weird)
	}
}

func TestInspectingExplainsWhatIsWrong(t *testing.T) {
	m, _ := mcpModule(t, nil)
	r := &mcpRPC{module: m}
	inspect := func(target *agentosv1.McpTarget) *agentosv1.InspectMcpServerResponse {
		t.Helper()
		got, err := r.InspectMcpServer(t.Context(), &agentosv1.InspectMcpServerRequest{Target: target})
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	typo := inspect(fakeTarget(t, func(s *agentosv1.McpServer) { s.RunWithoutAsking = []string{"ecco"} }))
	if len(typo.GetTools()) != 7 || len(typo.GetProblems()) != 1 || !strings.Contains(typo.GetProblems()[0], `has no tool "ecco"`) {
		t.Errorf("a typo: %v", typo)
	}
	missing := inspect(&agentosv1.McpTarget{Name: "notes", Server: &agentosv1.McpServer{StartCommand: []string{"no-such-program-for-mcp"}}})
	if len(missing.GetTools()) != 0 || len(missing.GetProblems()) != 1 || !strings.Contains(missing.GetProblems()[0], "  1. ") {
		t.Errorf("a missing program: %v", missing)
	}
	both := inspect(&agentosv1.McpTarget{Name: "notes", Server: &agentosv1.McpServer{}})
	if len(both.GetProblems()) != 1 || !strings.Contains(both.GetProblems()[0], "start_command") {
		t.Errorf("no settings: %v", both)
	}
	named := inspect(&agentosv1.McpTarget{Name: "my notes", Server: &agentosv1.McpServer{Url: "https://example.com/mcp"}})
	if len(named.GetProblems()) != 1 || !strings.Contains(named.GetProblems()[0], "name") {
		t.Errorf("a bad name: %v", named)
	}
	if err := m.Reload(kernel.Env{Settings: &Settings{Permissions: PermissionSettings{Never: []string{"mcp"}}}}); err != nil {
		t.Fatal(err)
	}
	off := inspect(fakeTarget(t, nil))
	if len(off.GetProblems()) != 1 || !strings.Contains(off.GetProblems()[0], `never = ["mcp"]`) {
		t.Errorf("MCP turned off: %v", off)
	}
}

func TestCallingAToolFromCode(t *testing.T) {
	m, _ := mcpModule(t, nil)
	r := &mcpRPC{module: m}
	folder := t.TempDir()
	call := func(tool, arguments string, change func(*agentosv1.McpServer)) (*agentosv1.CallMcpToolResponse, error) {
		target := fakeTarget(t, change)
		target.Folder = folder
		return r.CallMcpTool(t.Context(), &agentosv1.CallMcpToolRequest{Target: target, Tool: tool, ArgumentsJson: arguments})
	}
	echo, err := call("echo", `{"text": "hi"}`, nil)
	if err != nil || echo.GetFailed() || echo.GetText() != `you said {"text":"hi"}` {
		t.Errorf("echo = %v, %v", echo, err)
	}
	none, err := call("echo", "", nil)
	if err != nil || none.GetText() != "you said {}" {
		t.Errorf("no arguments = %v, %v", none, err)
	}
	fail, err := call("fail", "", nil)
	if err != nil || !fail.GetFailed() || fail.GetText() != "issue 7 does not exist" {
		t.Errorf("fail = %v, %v", fail, err)
	}
	pic, err := call("picture", "", nil)
	if err != nil || len(pic.GetImages()) != 1 || pic.GetImages()[0].GetMediaType() != "image/png" ||
		!slices.Contains(pic.GetAlso(), "a link to file:///tmp/x.txt (x.txt)") {
		t.Errorf("picture = %v, %v", pic, err)
	}
	for _, c := range []struct {
		tool, arguments string
		change          func(*agentosv1.McpServer)
		code            codes.Code
		reason          string
	}{
		{"echo", `["not", "an", "object"]`, nil, codes.InvalidArgument, codeMCPArguments},
		{"ecco", "", nil, codes.NotFound, codeMCPNoTool},
		{"pid", "", func(s *agentosv1.McpServer) { s.NeverUseTheseTools = []string{"pid"} }, codes.FailedPrecondition, codeMCPNoTool},
		{"echo", "", func(s *agentosv1.McpServer) { s.Headers = map[string]string{"A": "b"} }, codes.FailedPrecondition, codeMCPSettings},
	} {
		_, err := call(c.tool, c.arguments, c.change)
		if got, code := reason(err); got != c.reason || code != c.code {
			t.Errorf("%s %s: %v", c.tool, c.arguments, err)
		}
	}
}

func TestEachUserHasTheirOwnAccountUnlessTheDeveloperSaysNo(t *testing.T) {
	if !MCPServerFrom("hub", &agentosv1.McpServer{}).EachUserHasOwnAccount {
		t.Error("everyone shares one account by default")
	}
	if MCPServerFrom("hub", &agentosv1.McpServer{OneAccountForEveryone: true}).EachUserHasOwnAccount {
		t.Error("the developer's choice to share was not followed")
	}
}
