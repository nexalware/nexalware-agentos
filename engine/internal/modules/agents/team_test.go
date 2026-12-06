package agents

import (
	"errors"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

// byAgent answers as the agent whose instructions open the system message.
func byAgent(replies map[string]reply) reply {
	return func(req models.Request) (models.Completion, error) {
		instructions := req.Messages[0].Text()
		for prefix, fn := range replies {
			if strings.HasPrefix(instructions, prefix) {
				return fn(req)
			}
		}
		return models.Completion{}, errors.New("no agent has these instructions: " + instructions)
	}
}

func asTool(a *agentosv1.AgentSpec) *agentosv1.ToolSpec {
	return &agentosv1.ToolSpec{Name: a.GetName(), Description: "Asks the " + a.GetName() + ".", Kind: &agentosv1.ToolSpec_Agent{Agent: a}}
}

func researcher() *agentosv1.AgentSpec {
	a := agentSpec("researcher", "weather")
	a.Instructions = "You research."
	return a
}

func writer(crewAgents ...*agentosv1.AgentSpec) *agentosv1.AgentSpec {
	w := &agentosv1.AgentSpec{Name: "writer", Model: "nexalware/standard", Instructions: "You write."}
	for _, h := range crewAgents {
		w.Tools = append(w.Tools, asTool(h))
	}
	return w
}

const task = `{"task":"Find today's weather in Lagos."}`

func TestAnAgentUsesAnotherAsATool(t *testing.T) {
	replies := byAgent(map[string]reply{
		"You write.":    callThenSay("researcher", task, "Brief: Lagos is hot today."),
		"You research.": callThenSay("weather", `{"city":"Lagos"}`, "Lagos is 31C."),
	})
	h := newHarness(t, replies, replies)
	out := drive(start(t, t.Context(), h, writer(researcher()), "Write a weather brief."), map[string]toolFunc{"weather": weather})
	if out.err != nil || out.completed == nil {
		t.Fatalf("run failed: %v", out.err)
	}
	if out.completed.GetText() != "Brief: Lagos is hot today." {
		t.Fatalf("answer = %q", out.completed.GetText())
	}
	if strings.Contains(out.text, "31C") {
		t.Errorf("the researcher's words reached the user: %q", out.text)
	}
	if len(out.toolCalls) != 1 || out.toolCalls[0].GetAgent() != "researcher" || out.toolCalls[0].GetTool() != "weather" {
		t.Fatalf("the SDK was asked for %v", out.toolCalls)
	}
	if out.toolCalls[0].GetRunId() == out.completed.GetRunId() {
		t.Error("the researcher's tool call carries the writer's run id")
	}
	var childFirst, writerLast models.Request
	for _, req := range h.alpha.requests() {
		switch {
		case strings.HasPrefix(req.Messages[0].Text(), "You research.") && childFirst.Messages == nil:
			childFirst = req
		case strings.HasPrefix(req.Messages[0].Text(), "You write."):
			writerLast = req
		}
	}
	if len(childFirst.Messages) != 2 || childFirst.Messages[1].Text() != "Find today's weather in Lagos." {
		t.Errorf("the researcher saw more than its task: %v", childFirst.Messages)
	}
	if got := lastToolText(writerLast); got != `"Lagos is 31C."` {
		t.Errorf("the writer got %q from the researcher", got)
	}
	if got := out.completed.GetUsage().GetInputTokens(); got != 4000 {
		t.Errorf("usage counts %d input tokens; want both agents' 4000", got)
	}
	childProgress := 0
	for _, e := range out.events {
		if p := e.GetProgress(); p != nil && p.GetParentRunId() == out.completed.GetRunId() {
			childProgress++
		}
	}
	if childProgress == 0 {
		t.Error("no progress event names the writer as the researcher's parent")
	}
	if n := progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_TOOL_STARTED); n != 2 {
		t.Errorf("%d tool-started events; want one for the researcher and one for weather", n)
	}
}

func TestAFailingAgentToolGoesBackToTheParent(t *testing.T) {
	replies := byAgent(map[string]reply{
		"You write.": func(req models.Request) (models.Completion, error) {
			if toolResults(req) == 0 {
				return callThenSay("researcher", task, "")(req)
			}
			return models.Completion{Text: "Research failed: " + lastToolText(req), FinishReason: models.FinishStop, Usage: usage()}, nil
		},
		"You research.": func(models.Request) (models.Completion, error) {
			return models.Completion{}, models.Fail(models.CodeUnavailable, "provider down")
		},
	})
	h := newHarness(t, replies, replies)
	out := drive(start(t, t.Context(), h, writer(researcher()), "Write a brief."), nil)
	if out.err != nil || out.completed == nil {
		t.Fatalf("the writer's run failed with its researcher: %v", out.err)
	}
	if !strings.Contains(out.completed.GetText(), "researcher could not finish") {
		t.Errorf("answer = %q", out.completed.GetText())
	}
}

func TestAgentToolApprovalsPassUp(t *testing.T) {
	bank := bankAgent(moneyOptions{approval: true})
	bank.Instructions = "You bank."
	replies := byAgent(map[string]reply{
		"You write.": callThenSay("bank", `{"task":"Pay Ada 50."}`, "Done."),
		"You bank.":  steps("Paid.", []models.ToolCall{pay("Ada", 50)}),
	})
	h := newHarness(t, replies, replies)
	log := withActions(t, h)
	out, asked, executed := driveApproving(start(t, t.Context(), h, writer(bank), "Pay Ada"), approveAs("ops"), receipt)
	if out.completed == nil || out.completed.GetText() != "Done." {
		t.Fatalf("run = %v, %v", out.completed, out.err)
	}
	if len(asked) != 1 || asked[0].GetAgent() != "bank" || executed.count() != 1 || executed.calls[0].GetAgent() != "bank" {
		t.Fatalf("asked %v, ran %v", asked, executed.calls)
	}
	found := recorded(t, log, asked[0].GetRunId())
	if len(found) != 1 || found[0].Agent != "bank" || found[0].Approver != "ops" || found[0].Status != "done" {
		t.Fatalf("recorded %+v", found)
	}
}

func TestTheRunsBudgetCoversItsAgents(t *testing.T) {
	limit := 0.002
	replies := byAgent(map[string]reply{
		"You write.":    callThenSay("researcher", task, "Brief."),
		"You research.": callThenSay("weather", `{"city":"Lagos"}`, "31C."),
	})
	h := newHarness(t, replies, replies)
	w := writer(researcher())
	w.Limits = &agentosv1.AgentLimits{MaxCostUsd: &limit}
	out := drive(start(t, t.Context(), h, w, "Write a brief."), map[string]toolFunc{"weather": weather})
	if reason(out.err) != string(models.CodeLimitExceeded) {
		t.Fatalf("run ended with %v; want limit_exceeded once the agents together passed max_cost_usd", out.err)
	}
}

func TestBadAgentTreesAreRefused(t *testing.T) {
	deep := researcher()
	for _, name := range []string{"b", "c", "d"} {
		parent := &agentosv1.AgentSpec{Name: name, Instructions: "x"}
		parent.Tools = append(parent.Tools, asTool(deep))
		deep = parent
	}
	twin := researcher()
	twin.Name = "writer"
	remembering := researcher()
	remembering.Memory = true
	asking := asTool(researcher())
	asking.RequiresApproval = true
	withAsking := writer()
	withAsking.Tools = append(withAsking.Tools, asking)
	cases := map[string]*agentosv1.AgentSpec{
		"nested at most 3 levels":      deep,
		"two agents in this run":       writer(twin),
		"cannot have memory":           writer(remembering),
		"cannot require approval":      withAsking,
		"another tool is already name": writer(researcher(), researcher()),
	}
	h := newHarness(t, say("unused"), say("unused"))
	for want, spec := range cases {
		out := drive(start(t, t.Context(), h, spec, "hi"), nil)
		if reason(out.err) != string(models.CodeInvalidRequest) || !strings.Contains(out.err.Error(), want) {
			t.Errorf("%s: got %v", want, out.err)
		}
	}
}
