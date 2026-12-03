package agents

import (
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentosv1 "github.com/nexalware/agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/agentos/engine/internal/modules/actions"
	"github.com/nexalware/agentos/engine/internal/modules/models"
)

const helpersCatalog = `
[[chat]]
model = "alpha/m"
tier = "standard"
context_window = 100_000
features = ["tools", "helpers"]
price = { input = 1, output = 2 }

[[chat]]
model = "beta/m"
tier = "standard"
context_window = 100_000
features = ["tools", "helpers"]
price = { input = 1, output = 2 }

[[chat]]
model = "alpha/s"
tier = "small"
context_window = 100_000
features = ["tools"]
price = { input = 1, output = 2 }
`

// helperCall asks for a helper on one part.
func helperCall(id string, arguments map[string]any) models.ToolCall {
	text, _ := json.Marshal(arguments)
	return models.ToolCall{ID: id, Name: startHelper, Arguments: string(text)}
}

// collect asks for the next helper's answer.
func collect(id string) models.ToolCall {
	return models.ToolCall{ID: id, Name: nextResult, Arguments: `{"wait_seconds":5}`}
}

// leadOrHelper answers as the lead or as one of its helpers, told apart by their instructions.
func leadOrHelper(lead, helper reply) reply {
	return func(req models.Request) (models.Completion, error) {
		if strings.HasPrefix(req.Messages[0].Text(), helperNote) {
			return helper(req)
		}
		return lead(req)
	}
}

// cityHelper checks the weather of the city named in its task, then reports it.
func cityHelper(req models.Request) (models.Completion, error) {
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
			if !strings.HasPrefix(req.Messages[0].Text(), helperNote) && len(req.Messages) > len(last.Messages) {
				last = req
			}
		}
	}
	return last
}

func TestAnAgentLeadsHelpersAtTheSameTime(t *testing.T) {
	lead := steps("Both are 31C.",
		[]models.ToolCall{
			helperCall("s1", map[string]any{"task": "Weather in Lagos", "label": "Lagos", "tools": []string{"weather"}}),
			helperCall("s2", map[string]any{"task": "Weather in Kano", "label": "Kano"}),
		},
		[]models.ToolCall{collect("n1")},
		[]models.ToolCall{collect("n2")},
	)
	replies := leadOrHelper(lead, cityHelper)
	h := newHarnessWith(t, helpersCatalog, replies, replies)
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Weather in Lagos and Kano?"), map[string]toolFunc{"weather": weather})
	if out.err != nil || out.completed == nil || out.completed.GetText() != "Both are 31C." {
		t.Fatalf("run = %v, %v", out.completed, out.err)
	}
	if got := out.events[0].GetStarted().GetHelpers(); got != defaultHelpers {
		t.Errorf("RunStarted.helpers = %d; want %d", got, defaultHelpers)
	}
	if strings.Contains(out.text, "31C\n") || strings.Contains(out.text, "Lagos: 31C") {
		t.Errorf("a helper's words reached the user: %q", out.text)
	}
	results := strings.Join(toolTexts(lastLeadRequest(h)), "\n")
	for _, want := range []string{"Lagos: 31C", "Kano: 31C"} {
		if !strings.Contains(results, want) {
			t.Errorf("the lead never read %q; it read %s", want, results)
		}
	}
	if len(out.toolCalls) != 2 {
		t.Fatalf("the SDK was asked for %d tool calls; want one per helper", len(out.toolCalls))
	}
	for _, c := range out.toolCalls {
		if c.GetRunId() == out.completed.GetRunId() || c.GetAgent() != "lead" {
			t.Errorf("a helper's call carries run %s, agent %q", c.GetRunId(), c.GetAgent())
		}
	}
	summaries := out.completed.GetHelpers()
	if len(summaries) != 2 || summaries[0].GetTask() != "Lagos" || summaries[1].GetTask() != "Kano" {
		t.Fatalf("helpers = %v", summaries)
	}
	var helperCost float64
	for _, s := range summaries {
		if s.GetOutcome() != agentosv1.HelperOutcome_HELPER_OUTCOME_COMPLETED || s.GetModel() == "" || s.GetCostUsd() <= 0 {
			t.Errorf("summary = %v", s)
		}
		helperCost += s.GetCostUsd()
	}
	if out.completed.GetCostUsd() <= helperCost || out.completed.GetUsage().GetInputTokens() != 8000 {
		t.Errorf("the run's totals leave out its helpers: cost %v, usage %v", out.completed.GetCostUsd(), out.completed.GetUsage())
	}
	if progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_HELPER_STARTED) != 2 ||
		progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_HELPER_FINISHED) != 2 {
		t.Error("each helper should show as started and finished")
	}
	for _, p := range []*fakeProvider{h.alpha, h.beta} {
		for _, req := range p.requests() {
			isHelper := strings.HasPrefix(req.Messages[0].Text(), helperNote)
			offered := false
			for _, def := range req.Tools {
				offered = offered || def.Name == startHelper
			}
			if isHelper == offered {
				t.Errorf("helper=%v was offered start_helper=%v", isHelper, offered)
			}
			if isHelper && len(req.Messages) > 1 && !strings.HasPrefix(req.Messages[1].Text(), "Weather in ") {
				t.Errorf("a helper saw more than its task: %v", req.Messages[1].Text())
			}
		}
	}
}

func TestAHelperNeverGetsMoreThanItsAgent(t *testing.T) {
	lead := steps("Done.",
		[]models.ToolCall{
			helperCall("s1", map[string]any{"task": "Launch", "tools": []string{"launch_rockets"}}),
			helperCall("s2", map[string]any{"task": "Think hard", "tier": "frontier"}),
			helperCall("s3", map[string]any{"task": "Weather in Abuja", "tier": "small"}),
		},
		[]models.ToolCall{collect("n1")},
	)
	replies := leadOrHelper(lead, cityHelper)
	h := newHarnessWith(t, helpersCatalog, replies, replies)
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
		small = small || (strings.HasPrefix(req.Messages[0].Text(), helperNote) && req.Model == "s")
	}
	if !small || len(out.completed.GetHelpers()) != 1 {
		t.Errorf("the small helper did not run on the small tier: %v", out.completed.GetHelpers())
	}
}

func TestOnlyCapableModelsAndOwnersAllowHelpers(t *testing.T) {
	cases := map[string]struct {
		catalog string
		owner   int64
		want    int32
	}{
		"untested model":   {testCatalog, -1, 0},
		"owner turned off": {helpersCatalog, 0, 0},
		"owner caps":       {helpersCatalog, 2, 2},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarnessWith(t, c.catalog, say("Hi."), say("Hi."))
			h.module.helpers.Store(c.owner)
			out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Hi"), nil)
			if out.err != nil || out.events[0].GetStarted().GetHelpers() != c.want {
				t.Fatalf("helpers = %d, err = %v", out.events[0].GetStarted().GetHelpers(), out.err)
			}
			req := h.alpha.requests()[0]
			offered := len(req.Tools) > 1
			if offered != (c.want > 0) || strings.Contains(req.Messages[0].Text(), leadNote) != (c.want > 0) {
				t.Errorf("tools %v offered with helpers %d", req.Tools, c.want)
			}
		})
	}
	h := newHarnessWith(t, helpersCatalog, say("unused"), say("unused"))
	taken := agentSpec("lead", startHelper)
	out := drive(start(t, t.Context(), h, taken, "Hi"), nil)
	if reason(out.err) != string(models.CodeInvalidRequest) || !strings.Contains(out.err.Error(), "built-in tool for helpers") {
		t.Errorf("a tool named start_helper was accepted: %v", out.err)
	}
}

func TestAFailedHelperIsAnAnswerTheAgentCanUse(t *testing.T) {
	lead := func(req models.Request) (models.Completion, error) {
		switch toolResults(req) {
		case 0:
			return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{helperCall("s1", map[string]any{"task": "Weather in Accra", "label": "Accra"})}}, nil
		case 1:
			return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{collect("n1")}}, nil
		}
		return models.Completion{Text: "Missing: " + lastToolText(req), FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	broken := func(models.Request) (models.Completion, error) {
		return models.Completion{}, models.Fail(models.CodeUnavailable, "provider down")
	}
	replies := leadOrHelper(lead, broken)
	h := newHarnessWith(t, helpersCatalog, replies, replies)
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Weather in Accra?"), nil)
	if out.err != nil || out.completed == nil {
		t.Fatalf("the lead's run failed with its helper: %v", out.err)
	}
	if !strings.Contains(out.completed.GetText(), "could not finish") {
		t.Errorf("answer = %q", out.completed.GetText())
	}
	if s := out.completed.GetHelpers(); len(s) != 1 || s[0].GetOutcome() != agentosv1.HelperOutcome_HELPER_OUTCOME_FAILED {
		t.Errorf("helpers = %v", s)
	}
	for _, e := range out.events {
		if p := e.GetProgress(); p.GetKind() == agentosv1.ProgressKind_PROGRESS_KIND_HELPER_FAILED && strings.Contains(p.GetMessage(), "provider") {
			t.Errorf("the user saw a technical reason: %q", p.GetMessage())
		}
	}
}

func TestHelpersStopWhenTheAgentFinishes(t *testing.T) {
	lead := steps("I answered without waiting.", []models.ToolCall{helperCall("s1", map[string]any{"task": "Weather in Jos", "label": "Jos"})})
	replies := leadOrHelper(lead, cityHelper)
	h := newHarnessWith(t, helpersCatalog, replies, replies)
	began := time.Now()
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Weather?"), nil)
	if out.err != nil || out.completed == nil {
		t.Fatalf("run failed: %v", out.err)
	}
	if time.Since(began) > 5*time.Second {
		t.Errorf("the run waited %v for a helper it no longer needed", time.Since(began))
	}
	if s := out.completed.GetHelpers(); len(s) != 1 || s[0].GetOutcome() != agentosv1.HelperOutcome_HELPER_OUTCOME_CANCELLED {
		t.Fatalf("helpers = %v", s)
	}
	if progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_HELPER_CANCELLED) != 1 {
		t.Error("the stopped helper was not reported")
	}
}

func TestHelpersWaitForAFreeSlot(t *testing.T) {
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
			helperCall("s1", map[string]any{"task": "a"}),
			helperCall("s2", map[string]any{"task": "b"}),
			helperCall("s3", map[string]any{"task": "c"}),
		},
		[]models.ToolCall{collect("n1")}, []models.ToolCall{collect("n2")}, []models.ToolCall{collect("n3")},
	)
	replies := leadOrHelper(lead, slow)
	h := newHarnessWith(t, helpersCatalog, replies, replies)
	spec := agentSpec("lead")
	one := int32(1)
	spec.Helpers = &one
	out := drive(start(t, t.Context(), h, spec, "Go"), nil)
	if out.err != nil || len(out.completed.GetHelpers()) != 3 {
		t.Fatalf("run = %v, %v", out.completed, out.err)
	}
	if most.Load() != 1 {
		t.Errorf("%d helpers worked at once; helpers = 1", most.Load())
	}
}

func TestHelpersShareTheAgentsMoneyLimits(t *testing.T) {
	limit := 100.0
	bank := bankAgent(moneyOptions{approval: true, maxTotal: &limit})
	lead := steps("Done.",
		[]models.ToolCall{
			helperCall("s1", map[string]any{"task": "Pay Ada", "tools": []string{"send_money"}}),
			helperCall("s2", map[string]any{"task": "Pay Bo", "tools": []string{"send_money"}}),
		},
		[]models.ToolCall{collect("n1")}, []models.ToolCall{collect("n2")},
	)
	payer := func(req models.Request) (models.Completion, error) {
		who := strings.TrimPrefix(req.Messages[1].Text(), "Pay ")
		return steps("Paid.", []models.ToolCall{pay(who, 60)})(req)
	}
	replies := leadOrHelper(lead, payer)
	h := newHarnessWith(t, helpersCatalog, replies, replies)
	log := withActions(t, h)
	out, _, executed := driveApproving(start(t, t.Context(), h, bank, "Pay Ada and Bo 60 each"), approveAs("ops"), receipt)
	if out.completed == nil {
		t.Fatalf("run failed: %v", out.err)
	}
	if executed.count() != 1 {
		t.Fatalf("%d payments ran; max_total 100 allows one of 60", executed.count())
	}
	statuses := map[actions.Status]int{}
	for _, s := range out.completed.GetHelpers() {
		for _, a := range recorded(t, log, s.GetRunId()) {
			statuses[a.Status]++
		}
	}
	if statuses[actions.Done] != 1 || statuses[actions.Refused] != 1 {
		t.Errorf("recorded %v; want one done and one refused", statuses)
	}
}
