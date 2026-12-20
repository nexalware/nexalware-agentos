package agents

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/toolcounts"
)

func couldConnect(agent *agentosv1.AgentSpec) *agentosv1.AgentSpec {
	agent.CanBeConnected = []*agentosv1.ConnectableService{
		{Name: "notion", About: "pages and notes"}, {Name: "calendar", About: "meetings and events"},
		{Name: "shop", About: "already connected"},
	}
	return agent
}

func told(out outcome, kind agentosv1.ProgressKind) []*agentosv1.Progress {
	var found []*agentosv1.Progress
	for _, e := range out.events {
		if p := e.GetProgress(); p.GetKind() == kind {
			found = append(found, p)
		}
	}
	return found
}

func TestAServiceTheTaskNeedsIsSuggestedOnce(t *testing.T) {
	const connect = agentosv1.ProgressKind_PROGRESS_KIND_SERVICE_CAN_BE_CONNECTED
	cases := map[string][]models.ToolCall{
		"by its words":   {call("f1", findToolsName, map[string]any{"what": "save notes"})},
		"by its name":    {call("f1", findToolsName, map[string]any{"service": "notion"})},
		"by a tool call": {call("f1", "notion__create_page", nil)},
		"asked twice": {call("f1", findToolsName, map[string]any{"service": "notion"}),
			call("f2", findToolsName, map[string]any{"what": "save notes"})},
	}
	for name, calls := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, steps("Connect Notion first.", calls), say("unused"))
			withActions(t, h)
			withToolbox(t, h, tools.Settings{})
			out := drive(start(t, t.Context(), h, couldConnect(hostingAgent(t, &agentosv1.McpServer{})), "Save this in my notes"), nil)
			if out.err != nil {
				t.Fatal(out.err)
			}
			events := told(out, connect)
			if len(events) != 1 || events[0].GetService() != "notion" ||
				events[0].GetMessage() != "I could do this with Notion. Connect it, then ask me again." {
				t.Fatalf("the person must be told once: %v", events)
			}
			if answer := toolText(h, "f1"); !strings.Contains(answer, `"service":"notion"`) || strings.Contains(answer, "calendar") {
				t.Fatalf("find_tools = %s", answer)
			}
			if system := h.alpha.requests()[0].Messages[0].Text(); strings.Contains(strings.ToLower(system), "notion") {
				t.Fatalf("services that are not connected must not cost tokens in every request:\n%s", system)
			}
		})
	}
}

func TestAServiceIsNotSuggestedWhenConnectedToolsFit(t *testing.T) {
	h := newHarness(t, steps("Done.", []models.ToolCall{call("f1", findToolsName, map[string]any{"what": "read the build logs"})}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})

	out := drive(start(t, t.Context(), h, couldConnect(hostingAgent(t, &agentosv1.McpServer{})), "Hi"), nil)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if events := told(out, agentosv1.ProgressKind_PROGRESS_KIND_SERVICE_CAN_BE_CONNECTED); len(events) != 0 {
		t.Fatalf("nothing had to be connected: %v", events)
	}
	if found := toolText(h, "f1"); !strings.Contains(found, "shop__get_build_logs") || strings.Contains(found, "can_be_connected") {
		t.Fatalf("find_tools = %s", found)
	}
}

func TestANamedServiceIsSuggestedEvenWhenOtherToolsFit(t *testing.T) {
	cases := map[string]struct {
		message, what string
		want          int
	}{
		"the search names it":                   {"Hi", "read build logs from Notion", 1},
		"the person names it and it fits":       {"Find my Notion pages", "build logs pages", 1},
		"the person names it but it is not for": {"Why did our Notion import fail?", "read the build logs", 0},
		"part of another word":                  {"Hi", "read build logs about notional values", 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, steps("Done.", []models.ToolCall{call("f1", findToolsName, map[string]any{"what": c.what})}), say("unused"))
			withActions(t, h)
			withToolbox(t, h, tools.Settings{})
			out := drive(start(t, t.Context(), h, couldConnect(hostingAgent(t, &agentosv1.McpServer{})), c.message), nil)
			if out.err != nil {
				t.Fatal(out.err)
			}
			if events := told(out, agentosv1.ProgressKind_PROGRESS_KIND_SERVICE_CAN_BE_CONNECTED); len(events) != c.want {
				t.Fatalf("events = %v, want %d", events, c.want)
			}
			if found := toolText(h, "f1"); !strings.Contains(found, "shop__get_build_logs") {
				t.Fatalf("the tools that fit must still be given: %s", found)
			}
		})
	}
}

func TestTheButtonShowsWhenTheModelOnlySaysToConnect(t *testing.T) {
	cases := map[string]struct {
		message, answer string
		calls           []models.ToolCall
		want            int
	}{
		"said without searching": {"Find my Notion pages", "Please connect Notion first.", nil, 1},
		"not named in answer":    {"Find my Notion pages", "Which pages do you mean?", nil, 0},
		"not named by person":    {"Hi", "Hello. I could also work with Notion.", nil, 0},
		"a tool did the work": {"Why did our Notion import fail?", "The Notion import ran out of memory.",
			[]models.ToolCall{call("c1", "shop__get_build_logs", nil)}, 0},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			script := say(c.answer)
			if c.calls != nil {
				script = steps(c.answer, c.calls)
			}
			h := newHarness(t, script, say("unused"))
			withActions(t, h)
			withToolbox(t, h, tools.Settings{})
			server := &agentosv1.McpServer{RunWithoutAsking: []string{"get_build_logs"}}
			out := drive(start(t, t.Context(), h, couldConnect(hostingAgent(t, server)), c.message), nil)
			if out.err != nil {
				t.Fatal(out.err)
			}
			if events := told(out, agentosv1.ProgressKind_PROGRESS_KIND_SERVICE_CAN_BE_CONNECTED); len(events) != c.want {
				t.Fatalf("events = %v, want %d", events, c.want)
			}
		})
	}
}

func TestAnAgentWithNothingConnectedCanStillSuggest(t *testing.T) {
	h := newHarness(t, steps("Connect Notion.", []models.ToolCall{call("f1", findToolsName, map[string]any{"what": "write a page"})}), say("unused"))
	out := drive(start(t, t.Context(), h, couldConnect(agentSpec("worker")), "Write a page"), nil)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if events := told(out, agentosv1.ProgressKind_PROGRESS_KIND_SERVICE_CAN_BE_CONNECTED); len(events) != 1 {
		t.Fatalf("events = %v", events)
	}
}

func TestConnectableServicesAreChecked(t *testing.T) {
	cases := map[string]struct {
		list []*agentosv1.ConnectableService
		find agentosv1.FindTools
		want string
	}{
		"no about":   {list: []*agentosv1.ConnectableService{{Name: "notion"}}, want: "needs an about"},
		"bad name":   {list: []*agentosv1.ConnectableService{{Name: "my notes", About: "x"}}, want: "letters, digits"},
		"twice":      {list: []*agentosv1.ConnectableService{{Name: "a", About: "x"}, {Name: "a", About: "y"}}, want: "listed twice"},
		"turned off": {list: []*agentosv1.ConnectableService{{Name: "a", About: "x"}}, find: agentosv1.FindTools_FIND_TOOLS_NEVER, want: "needs find_tools"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, say("unused"), say("unused"))
			agent := agentSpec("worker")
			agent.CanBeConnected, agent.FindTools = c.list, c.find
			if out := drive(start(t, t.Context(), h, agent, "Hi"), nil); out.err == nil || !strings.Contains(out.err.Error(), c.want) {
				t.Fatalf("err = %v", out.err)
			}
		})
	}
}

func TestAServiceConnectedDuringTheConversationIsMarkedNew(t *testing.T) {
	h := newHarness(t, say("Hello."), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	withMemory(t, h, memory.Settings{})
	before := hostingAgent(t, &agentosv1.McpServer{})
	before.Memory = true
	after := hostingAgent(t, &agentosv1.McpServer{})
	after.Memory = true
	after.Tools = append(after.Tools, &agentosv1.ToolSpec{Name: "notion", Kind: &agentosv1.ToolSpec_Mcp{Mcp: &agentosv1.McpServer{Url: hostingServer(t)}}})

	for i, c := range []struct {
		agent  *agentosv1.AgentSpec
		thread string
		isNew  []string
	}{{before, "chat", nil}, {before, "chat", nil}, {after, "chat", []string{"notion"}}, {after, "chat", nil}, {after, "another", nil}} {
		if out := drive(startIn(t, t.Context(), h, c.agent, "Hi", c.thread), nil); out.err != nil {
			t.Fatal(out.err)
		}
		requests := h.alpha.requests()
		system := requests[len(requests)-1].Messages[0].Text()
		if strings.Count(system, "NEW, connected") != len(c.isNew) {
			t.Fatalf("message %d: want new %v in:\n%s", i+1, c.isNew, system)
		}
		for _, name := range c.isNew {
			if !strings.Contains(system, "- "+name+": NEW, connected") {
				t.Fatalf("message %d: %s is not marked:\n%s", i+1, name, system)
			}
		}
	}
}

func TestLookingForAToolIsShownOncePerService(t *testing.T) {
	h := newHarness(t, steps("Done.",
		[]models.ToolCall{call("f1", findToolsName, map[string]any{"what": "domains", "service": "shop"})},
		[]models.ToolCall{call("f2", findToolsName, map[string]any{"what": "roll back", "service": "shop"})}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})

	out := drive(start(t, t.Context(), h, hostingAgent(t, &agentosv1.McpServer{}), "Hi"), nil)
	events := told(out, agentosv1.ProgressKind_PROGRESS_KIND_LOOKING_FOR_TOOLS)
	if out.err != nil || len(events) != 1 || events[0].GetMessage() != "Looking for the right tool in Shop…" {
		t.Fatalf("events = %v, err = %v", events, out.err)
	}
}

func popular(t *testing.T, h *harness, agent *agentosv1.AgentSpec, users int, names ...string) {
	t.Helper()
	counts := toolcounts.New("", nil, h.module.log.Load)
	t.Cleanup(counts.Close)
	h.module.counts.Store(counts)
	session, err := h.module.toolbox.Open("", "worker")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	sp, err := parseSpec(context.Background(), agent, h.module.toolbox, session)
	if err != nil {
		t.Fatal(err)
	}
	for i := range users {
		for _, name := range names {
			counts.Used(sp.lists["shop"], name, fmt.Sprintf("other%d", i))
		}
	}
	counts.Save()
}

func TestMostUsedToolsAreReadyOnlyForAgentsThatHaveThem(t *testing.T) {
	h := newHarness(t, say("Hello."), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})
	popular(t, h, agent, 5, "shop__list_projects", "shop__delete_project")

	if out := drive(start(t, t.Context(), h, agent, "Hi"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	if got := offered(h.alpha.requests()[0]); !slices.Equal(got, []string{findToolsName, "shop__list_projects"}) {
		t.Fatalf("want the popular tool and never the blocked one, got %v", got)
	}
	fewer := hostingAgent(t, &agentosv1.McpServer{NeverUseTheseTools: []string{"list_projects"}})
	if out := drive(start(t, t.Context(), h, fewer, "Hi"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	if got := offered(h.alpha.requests()[1]); !slices.Equal(got, []string{findToolsName}) {
		t.Fatalf("a person with other tools must not get this list's popular tools, got %v", got)
	}
	h.module.counts.Store(nil)
	if out := drive(start(t, t.Context(), h, agent, "Hi"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	if got := offered(h.alpha.requests()[2]); !slices.Equal(got, []string{findToolsName}) {
		t.Fatalf("turned off, nothing is ready, got %v", got)
	}
}

func TestOnlyToolsThatRanCount(t *testing.T) {
	h := newHarness(t, steps("Done.", []models.ToolCall{call("l1", "shop__list_domains", nil)}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})
	popular(t, h, agent, 4, "shop__list_domains")
	deny := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approver: "ada"}}
	}
	for _, c := range []struct {
		answer approver
		ready  bool
	}{{deny, false}, {approveAs("ada"), true}} {
		if out, _, _ := driveApproving(start(t, t.Context(), h, agent, "Hi"), c.answer, receipt); out.err != nil {
			t.Fatal(out.err)
		}
		h.module.counts.Load().Save()
		if out, _, _ := driveApproving(start(t, t.Context(), h, agent, "Hi"), deny, receipt); out.err != nil {
			t.Fatal(out.err)
		}
		requests := h.alpha.requests()
		if got := offered(requests[len(requests)-2]); slices.Contains(got, "shop__list_domains") != c.ready {
			t.Fatalf("ready must be %v, got %v", c.ready, got)
		}
	}
}

func TestMostUsedToolsAreDroppedFirstWhenARequestIsTooBig(t *testing.T) {
	tooSmall := func(req models.Request) (models.Completion, error) {
		if slices.Contains(offered(req), "shop__list_projects") {
			return models.Completion{}, &models.Error{Code: models.CodeRejected, Provider: "alpha", Message: "too large", Retryable: true,
				Detail: "Request too large for model `m` on tokens per minute (TPM): Limit 8000, Requested 9000"}
		}
		return models.Completion{Text: "Done.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	h := newHarness(t, tooSmall, tooSmall)
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{})
	popular(t, h, agent, 5, "shop__list_projects")

	if out := drive(start(t, t.Context(), h, agent, "Hi"), nil); out.err != nil || out.completed.GetText() != "Done." {
		t.Fatalf("got %v, %v", out.completed, out.err)
	}
}

func TestTooManyToolsSaysWhichServiceAndWhatToDo(t *testing.T) {
	small := strings.ReplaceAll(testCatalog, "100_000", "4_500")
	h := newHarnessWith(t, small, say("unused"), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	var logs bytes.Buffer
	h.module.log.Store(slog.New(slog.NewJSONHandler(&logs, nil)))
	agent := hostingAgent(t, &agentosv1.McpServer{})
	agent.FindTools = agentosv1.FindTools_FIND_TOOLS_NEVER
	for i := range 20 {
		agent.Tools = append(agent.Tools, &agentosv1.ToolSpec{Name: fmt.Sprintf("own%d", i), Description: strings.Repeat("word ", 300),
			ParametersJson: `{"type":"object"}`, Kind: &agentosv1.ToolSpec_Function{Function: &agentosv1.FunctionTool{}}})
	}
	out := drive(start(t, t.Context(), h, agent, "Hi"), nil)
	if out.err == nil || !strings.Contains(out.err.Error(), tooManyToolsForPerson) {
		t.Fatalf("err = %v", out.err)
	}
	developer := forDeveloper(out.err)
	for _, want := range []string{"Biggest: the agent's own tools", "20 tools", "4,500 tokens", `find_tools="always"`} {
		if !strings.Contains(developer, want) || !strings.Contains(strings.ReplaceAll(logs.String(), `\"`, `"`), want) {
			t.Fatalf("%q is missing from the developer's message or the log: %s", want, developer)
		}
	}
	if len(h.alpha.requests()) != 0 {
		t.Fatal("a request that cannot fit must not be sent")
	}
}

func TestALongMessageIsNotBlamedOnTools(t *testing.T) {
	h := newHarnessWith(t, strings.ReplaceAll(testCatalog, "100_000", "4_500"), say("unused"), say("unused"))
	out := drive(start(t, t.Context(), h, agentSpec("worker"), strings.Repeat("word ", 5000)), nil)
	if out.err == nil || !strings.Contains(out.err.Error(), models.TooBigToReadForPerson) {
		t.Fatalf("err = %v", out.err)
	}
}

func TestTheRunLogSaysWhichToolsWerePickedAndFound(t *testing.T) {
	h := newHarness(t, steps("Done.", []models.ToolCall{call("f1", findToolsName, map[string]any{"what": "add a domain"})}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	var logs bytes.Buffer
	h.module.log.Store(slog.New(slog.NewJSONHandler(&logs, nil)))
	if out := drive(start(t, t.Context(), h, hostingAgent(t, &agentosv1.McpServer{}), "Read the runtime logs"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	line := ends(t, &logs)[kindAgent][0]
	if !strings.Contains(fmt.Sprint(line["tools_picked"]), "shop__get_runtime_logs") ||
		!strings.Contains(fmt.Sprint(line["tools_found"]), "shop__add_domain") || line["tool_tokens"].(float64) <= 0 || line["user"] != "u1" {
		t.Fatalf("line = %v", line)
	}
}
