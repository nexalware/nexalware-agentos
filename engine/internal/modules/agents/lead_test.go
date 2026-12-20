package agents

import (
	"errors"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

const leadCatalog = `
[[chat]]
model = "alpha/everyday"
tier = "standard"
context_window = 100_000
features = ["tools", "crew_agents"]
price = { input = 1, output = 2 }
thinking = ["high"]

[[chat]]
model = "beta/strongest"
tier = "frontier"
context_window = 100_000
features = ["tools", "crew_agents"]
price = { input = 4, output = 20 }
thinking = ["high"]
`

func TestTheStrongestModelTakesOverOnlyToLeadSeveralTasks(t *testing.T) {
	lead := steps("Both are 31C.",
		[]models.ToolCall{crewAgentCall("s1", map[string]any{"task": "Weather in Lagos"}), crewAgentCall("s2", map[string]any{"task": "Weather in Kano"})},
		[]models.ToolCall{collect("n1")}, []models.ToolCall{collect("n2")})
	replies := leadOrCrewAgent(lead, cityCrewAgent)
	for _, c := range []struct {
		model  string
		leader string
	}{{models.AgentAlias, "strongest"}, {"alpha/everyday", "everyday"}} {
		h := newHarnessWith(t, leadCatalog, replies, replies)
		agent := agentSpec("lead", "weather")
		agent.Model = c.model
		out := drive(start(t, t.Context(), h, agent, "Weather in Lagos and Kano?"), map[string]toolFunc{"weather": weather})
		if out.err != nil {
			t.Fatal(out.err)
		}
		for _, p := range []*fakeProvider{h.alpha, h.beta} {
			for _, req := range p.requests() {
				crew := strings.HasPrefix(req.Messages[0].Text(), crewAgentNote)
				first := len(toolTexts(req)) == 0
				want, thinks := "everyday", models.Thinking("")
				if !crew && !first {
					want, thinks = c.leader, models.ThinkHigh
				}
				if req.Model != want || req.Thinking != thinks {
					t.Errorf("%s: crew agent %v, first step %v: used %s thinking %q, want %s thinking %q",
						c.model, crew, first, req.Model, req.Thinking, want, thinks)
				}
			}
		}
	}

	h := newHarnessWith(t, leadCatalog, say("It is 4pm."), say("unused"))
	agent := agentSpec("lead", "weather")
	agent.Model = models.AgentAlias
	if out := drive(start(t, t.Context(), h, agent, "What time is it?"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	if len(h.beta.requests()) != 0 || h.alpha.requests()[0].Thinking != "" {
		t.Error("one simple question must use the everyday model and its own thinking")
	}
}

func TestTheAgentThinksHarderWhereItPays(t *testing.T) {
	levels := func(h *harness) []models.Thinking {
		var out []models.Thinking
		for _, req := range h.alpha.requests() {
			out = append(out, req.Thinking)
		}
		return out
	}
	ask := func(id string) []models.ToolCall {
		return []models.ToolCall{call(id, "weather", map[string]any{"city": "Lagos"})}
	}

	h := newHarnessWith(t, leadCatalog, steps("Sorry.", ask("a"), ask("b")), say("unused"))
	agent := agentSpec("worker", "weather")
	agent.Model = "alpha/everyday"
	out := drive(start(t, t.Context(), h, agent, "Weather?"), map[string]toolFunc{
		"weather": func(string) (string, error) { return "", errors.New("the service is down") }})
	if out.err != nil {
		t.Fatal(out.err)
	}
	if got := levels(h); len(got) != 3 || got[0] != "" || got[1] != "" || got[2] != models.ThinkHigh {
		t.Errorf("after two failures: %q", got)
	}

	h = newHarnessWith(t, leadCatalog, steps("I did not.", []models.ToolCall{pay("Ada", 5)}), say("unused"))
	withActions(t, h)
	agent = bankAgent(moneyOptions{approval: true, effects: []agentosv1.Effect{agentosv1.Effect_EFFECT_FILES}})
	agent.Model = "alpha/everyday"
	no := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approver: "dare"}}
	}
	if out, _, _ := driveApproving(start(t, t.Context(), h, agent, "Do it"), no, receipt); out.err != nil {
		t.Fatal(out.err)
	}
	if got := levels(h); len(got) != 2 || got[0] != "" || got[1] != models.ThinkHigh {
		t.Errorf("after a no: %q", got)
	}

	h = newHarnessWith(t, leadCatalog, say("Hello."), say("unused"))
	withActions(t, h)
	agent = bankAgent(moneyOptions{approval: true})
	agent.Model = "alpha/everyday"
	if out := drive(start(t, t.Context(), h, agent, "Hi"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	if got := levels(h); got[0] != models.ThinkHigh {
		t.Errorf("with a tool that spends money: %q", got)
	}
}
