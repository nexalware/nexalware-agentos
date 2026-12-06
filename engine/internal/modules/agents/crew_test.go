package agents

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

const crewAgentsCatalog = `
[[chat]]
model = "alpha/m"
tier = "standard"
context_window = 100_000
features = ["tools", "crew_agents"]
price = { input = 1, output = 2 }

[[chat]]
model = "beta/m"
tier = "standard"
context_window = 100_000
features = ["tools", "crew_agents"]
price = { input = 1, output = 2 }

[[chat]]
model = "alpha/s"
tier = "small"
context_window = 100_000
features = ["tools"]
price = { input = 1, output = 2 }
`

// crewAgentCall asks for a crew agent on one part.
func crewAgentCall(id string, arguments map[string]any) models.ToolCall {
	text, _ := json.Marshal(arguments)
	return models.ToolCall{ID: id, Name: startCrewAgent, Arguments: string(text)}
}

// collect asks for the next crew agent's answer.
func collect(id string) models.ToolCall {
	return models.ToolCall{ID: id, Name: nextResult, Arguments: `{"wait_seconds":5}`}
}

// leadOrCrewAgent answers as the lead or as one of its crew agents, told apart by their instructions.
func leadOrCrewAgent(lead, crewAgent reply) reply {
	return func(req models.Request) (models.Completion, error) {
		if strings.HasPrefix(req.Messages[0].Text(), crewAgentNote) {
			return crewAgent(req)
		}
		return lead(req)
	}
}

// cityCrewAgent checks the weather of the city named in its task, then reports it.
func cityCrewAgent(req models.Request) (models.Completion, error) {
	task := req.Messages[1].Text()
	city := strings.TrimPrefix(task, "Weather in ")
	return callThenSay("weather", `{"city":"`+city+`"}`, city+": 31C")(req)
}

// toolTexts returns every tool result the model read, in order.
func toolTexts(req models.Request) []string {
	var out []string
	for _, m := range req.Messages {
		if m.Role == models.RoleTool {
			out = append(out, m.Text())
		}
	}
	return out
}

func lastLeadRequest(h *harness) models.Request {
	var last models.Request
	for _, p := range []*fakeProvider{h.alpha, h.beta} {
		for _, req := range p.requests() {
			if !strings.HasPrefix(req.Messages[0].Text(), crewAgentNote) && len(req.Messages) > len(last.Messages) {
				last = req
			}
		}
	}
	return last
}

func TestAnAgentLeadsCrewAgentsAtTheSameTime(t *testing.T) {
	lead := steps("Both are 31C.",
		[]models.ToolCall{
			crewAgentCall("s1", map[string]any{"task": "Weather in Lagos", "label": "Lagos", "tools": []string{"weather"}}),
			crewAgentCall("s2", map[string]any{"task": "Weather in Kano", "label": "Kano"}),
		},
		[]models.ToolCall{collect("n1")},
		[]models.ToolCall{collect("n2")},
	)
	replies := leadOrCrewAgent(lead, cityCrewAgent)
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Weather in Lagos and Kano?"), map[string]toolFunc{"weather": weather})
	if out.err != nil || out.completed == nil || out.completed.GetText() != "Both are 31C." {
		t.Fatalf("run = %v, %v", out.completed, out.err)
	}
	if got := out.events[0].GetStarted().GetCrewAgents(); got != defaultCrewAgents {
		t.Errorf("RunStarted.crew_agents = %d; want %d", got, defaultCrewAgents)
	}
	if strings.Contains(out.text, "31C\n") || strings.Contains(out.text, "Lagos: 31C") {
		t.Errorf("a crew agent's words reached the user: %q", out.text)
	}
	results := strings.Join(toolTexts(lastLeadRequest(h)), "\n")
	for _, want := range []string{"Lagos: 31C", "Kano: 31C"} {
		if !strings.Contains(results, want) {
			t.Errorf("the lead never read %q; it read %s", want, results)
		}
	}
	if len(out.toolCalls) != 2 {
		t.Fatalf("the SDK was asked for %d tool calls; want one per crew agent", len(out.toolCalls))
	}
	for _, c := range out.toolCalls {
		if c.GetRunId() == out.completed.GetRunId() || c.GetAgent() != "lead" {
			t.Errorf("a crew agent's call carries run %s, agent %q", c.GetRunId(), c.GetAgent())
		}
	}
	summaries := out.completed.GetCrewAgents()
	if len(summaries) != 2 || summaries[0].GetTask() != "Lagos" || summaries[1].GetTask() != "Kano" {
		t.Fatalf("crew agents = %v", summaries)
	}
	var crewAgentCost float64
	for _, s := range summaries {
		if s.GetOutcome() != agentosv1.CrewAgentOutcome_CREW_AGENT_OUTCOME_COMPLETED || s.GetModel() == "" || s.GetCostUsd() <= 0 {
			t.Errorf("summary = %v", s)
		}
		crewAgentCost += s.GetCostUsd()
	}
	if out.completed.GetCostUsd() <= crewAgentCost || out.completed.GetUsage().GetInputTokens() != 8000 {
		t.Errorf("the run's totals leave out its crew agents: cost %v, usage %v", out.completed.GetCostUsd(), out.completed.GetUsage())
	}
	if progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_STARTED) != 2 ||
		progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_FINISHED) != 2 {
		t.Error("each crew agent should show as started and finished")
	}
	for _, p := range []*fakeProvider{h.alpha, h.beta} {
		for _, req := range p.requests() {
			isCrewAgent := strings.HasPrefix(req.Messages[0].Text(), crewAgentNote)
			offered := false
			for _, def := range req.Tools {
				offered = offered || def.Name == startCrewAgent
			}
			if isCrewAgent == offered {
				t.Errorf("crew agent=%v was offered start_crew_agent=%v", isCrewAgent, offered)
			}
			if isCrewAgent && len(req.Messages) > 1 && !strings.HasPrefix(req.Messages[1].Text(), "Weather in ") {
				t.Errorf("a crew agent saw more than its task: %v", req.Messages[1].Text())
			}
		}
	}
}

func TestACrewAgentNeverGetsMoreThanItsAgent(t *testing.T) {
	lead := steps("Done.",
		[]models.ToolCall{
			crewAgentCall("s1", map[string]any{"task": "Launch", "tools": []string{"launch_rockets"}}),
			crewAgentCall("s2", map[string]any{"task": "Think hard", "tier": "frontier"}),
			crewAgentCall("s3", map[string]any{"task": "Weather in Abuja", "tier": "small"}),
		},
		[]models.ToolCall{collect("n1")},
	)
	replies := leadOrCrewAgent(lead, cityCrewAgent)
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Go"), map[string]toolFunc{"weather": weather})
	if out.err != nil || out.completed == nil {
		t.Fatalf("run failed: %v", out.err)
	}
	results := toolTexts(lastLeadRequest(h))
	if !strings.Contains(results[0], `no tool named "launch_rockets"`) || !strings.Contains(results[1], "cheaper tier only") {
		t.Fatalf("results = %v", results)
	}
	small := false
	for _, req := range h.alpha.requests() {
		small = small || (strings.HasPrefix(req.Messages[0].Text(), crewAgentNote) && req.Model == "s")
	}
	if !small || len(out.completed.GetCrewAgents()) != 1 {
		t.Errorf("the small crew agent did not run on the small tier: %v", out.completed.GetCrewAgents())
	}
}

func TestOnlyCapableModelsAndOwnersAllowCrewAgents(t *testing.T) {
	cases := map[string]struct {
		catalog string
		owner   int64
		want    int32
	}{
		"untested model":   {testCatalog, -1, 0},
		"owner turned off": {crewAgentsCatalog, 0, 0},
		"owner caps":       {crewAgentsCatalog, 2, 2},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarnessWith(t, c.catalog, say("Hi."), say("Hi."))
			h.module.crewAgents.Store(c.owner)
			out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Hi"), nil)
			if out.err != nil || out.events[0].GetStarted().GetCrewAgents() != c.want {
				t.Fatalf("crew agents = %d, err = %v", out.events[0].GetStarted().GetCrewAgents(), out.err)
			}
			req := h.alpha.requests()[0]
			offered := len(req.Tools) > 1
			if offered != (c.want > 0) || strings.Contains(req.Messages[0].Text(), leadNote) != (c.want > 0) {
				t.Errorf("tools %v offered with crew agents %d", req.Tools, c.want)
			}
		})
	}
	h := newHarnessWith(t, crewAgentsCatalog, say("unused"), say("unused"))
	taken := agentSpec("lead", startCrewAgent)
	out := drive(start(t, t.Context(), h, taken, "Hi"), nil)
	if reason(out.err) != string(models.CodeInvalidRequest) || !strings.Contains(out.err.Error(), "built-in tool for crew agents") {
		t.Errorf("a tool named start_crew_agent was accepted: %v", out.err)
	}
}

func TestAFailedCrewAgentIsAnAnswerTheAgentCanUse(t *testing.T) {
	lead := func(req models.Request) (models.Completion, error) {
		switch toolResults(req) {
		case 0:
			return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{crewAgentCall("s1", map[string]any{"task": "Weather in Accra", "label": "Accra"})}}, nil
		case 1:
			return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{collect("n1")}}, nil
		}
		return models.Completion{Text: "Missing: " + lastToolText(req), FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	broken := func(models.Request) (models.Completion, error) {
		return models.Completion{}, models.Fail(models.CodeUnavailable, "provider down")
	}
	replies := leadOrCrewAgent(lead, broken)
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Weather in Accra?"), nil)
	if out.err != nil || out.completed == nil {
		t.Fatalf("the lead's run failed with its crew agent: %v", out.err)
	}
	if !strings.Contains(out.completed.GetText(), "could not finish") {
		t.Errorf("answer = %q", out.completed.GetText())
	}
	if s := out.completed.GetCrewAgents(); len(s) != 1 || s[0].GetOutcome() != agentosv1.CrewAgentOutcome_CREW_AGENT_OUTCOME_FAILED {
		t.Errorf("crew agents = %v", s)
	}
	for _, e := range out.events {
		if p := e.GetProgress(); p.GetKind() == agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_FAILED && strings.Contains(p.GetMessage(), "provider") {
			t.Errorf("the user saw a technical reason: %q", p.GetMessage())
		}
	}
}

func TestCrewAgentsStopWhenTheAgentFinishes(t *testing.T) {
	lead := steps("I answered without waiting.", []models.ToolCall{crewAgentCall("s1", map[string]any{"task": "Weather in Jos", "label": "Jos"})})
	replies := leadOrCrewAgent(lead, cityCrewAgent)
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	began := time.Now()
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Weather?"), nil)
	if out.err != nil || out.completed == nil {
		t.Fatalf("run failed: %v", out.err)
	}
	if time.Since(began) > 5*time.Second {
		t.Errorf("the run waited %v for a crew agent it no longer needed", time.Since(began))
	}
	if s := out.completed.GetCrewAgents(); len(s) != 1 || s[0].GetOutcome() != agentosv1.CrewAgentOutcome_CREW_AGENT_OUTCOME_CANCELLED {
		t.Fatalf("crew agents = %v", s)
	}
	if progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_CANCELLED) != 1 {
		t.Error("the stopped crew agent was not reported")
	}
}

func TestCrewAgentsWaitForAFreeSlot(t *testing.T) {
	var now, most atomic.Int32
	slow := func(req models.Request) (models.Completion, error) {
		n := now.Add(1)
		defer now.Add(-1)
		for {
			m := most.Load()
			if n <= m || most.CompareAndSwap(m, n) {
				break
			}
		}
		time.Sleep(50 * time.Millisecond)
		return models.Completion{Text: "done", FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	lead := steps("All done.",
		[]models.ToolCall{
			crewAgentCall("s1", map[string]any{"task": "a"}),
			crewAgentCall("s2", map[string]any{"task": "b"}),
			crewAgentCall("s3", map[string]any{"task": "c"}),
		},
		[]models.ToolCall{collect("n1")}, []models.ToolCall{collect("n2")}, []models.ToolCall{collect("n3")},
	)
	replies := leadOrCrewAgent(lead, slow)
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	spec := agentSpec("lead")
	one := int32(1)
	spec.CrewAgents = &one
	out := drive(start(t, t.Context(), h, spec, "Go"), nil)
	if out.err != nil || len(out.completed.GetCrewAgents()) != 3 {
		t.Fatalf("run = %v, %v", out.completed, out.err)
	}
	if most.Load() != 1 {
		t.Errorf("%d crew agents worked at once; crew agents = 1", most.Load())
	}
}

func TestCrewAgentsShareTheAgentsMoneyLimits(t *testing.T) {
	limit := 100.0
	bank := bankAgent(moneyOptions{approval: true, maxTotal: &limit})
	lead := steps("Done.",
		[]models.ToolCall{
			crewAgentCall("s1", map[string]any{"task": "Pay Ada", "tools": []string{"send_money"}}),
			crewAgentCall("s2", map[string]any{"task": "Pay Bo", "tools": []string{"send_money"}}),
		},
		[]models.ToolCall{collect("n1")}, []models.ToolCall{collect("n2")},
	)
	payer := func(req models.Request) (models.Completion, error) {
		who := strings.TrimPrefix(req.Messages[1].Text(), "Pay ")
		return steps("Paid.", []models.ToolCall{pay(who, 60)})(req)
	}
	replies := leadOrCrewAgent(lead, payer)
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	log := withActions(t, h)
	out, _, executed := driveApproving(start(t, t.Context(), h, bank, "Pay Ada and Bo 60 each"), approveAs("ops"), receipt)
	if out.completed == nil {
		t.Fatalf("run failed: %v", out.err)
	}
	if executed.count() != 1 {
		t.Fatalf("%d payments ran; max_total 100 allows one of 60", executed.count())
	}
	statuses := map[actions.Status]int{}
	for _, s := range out.completed.GetCrewAgents() {
		for _, a := range recorded(t, log, s.GetRunId()) {
			statuses[a.Status]++
		}
	}
	if statuses[actions.Done] != 1 || statuses[actions.Refused] != 1 {
		t.Errorf("recorded %v; want one done and one refused", statuses)
	}
}
