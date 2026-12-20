package agents

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"google.golang.org/grpc"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

const moneySchema = `{"type":"object","properties":{"to":{"type":"string"},"amount":{"type":"number"}},"required":["to","amount"],"additionalProperties":false}`

func withActions(t *testing.T, h *harness) *actions.Module {
	t.Helper()
	m := actions.NewModule()
	if err := m.Start(t.Context(), kernel.Env{Settings: &actions.Settings{Path: filepath.Join(t.TempDir(), "actions.db")}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	h.module.actions = m
	return m
}

func recorded(t *testing.T, m *actions.Module, runID string) []actions.Action {
	t.Helper()
	l, release, err := m.Use(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	found, err := l.List(t.Context(), actions.Filter{RunID: runID, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	for i, j := 0, len(found)-1; i < j; i, j = i+1, j-1 {
		found[i], found[j] = found[j], found[i]
	}
	return found
}

type moneyOptions struct {
	approval  bool
	effects   []agentosv1.Effect
	maxAmount *float64
	maxTotal  *float64
}

func bankAgent(o moneyOptions) *agentosv1.AgentSpec {
	a := agentSpec("bank")
	effects := o.effects
	if effects == nil {
		effects = []agentosv1.Effect{agentosv1.Effect_EFFECT_MONEY}
	}
	a.Tools = append(a.Tools, &agentosv1.ToolSpec{
		Name: "send_money", Description: "Send money.", ParametersJson: moneySchema,
		RequiresApproval: o.approval, Effects: effects,
		Limits: &agentosv1.ToolLimits{AmountArgument: "amount", MaxAmount: o.maxAmount, MaxTotal: o.maxTotal},
		Kind:   &agentosv1.ToolSpec_Function{Function: &agentosv1.FunctionTool{}},
	})
	return a
}

func pay(to string, amount int) models.ToolCall {
	return models.ToolCall{ID: "m-" + to, Name: "send_money", Arguments: `{"to":"` + to + `","amount":` + itoa(amount) + `}`}
}

func itoa(n int) string {
	return strings.TrimSpace(strings.Repeat(" ", 0) + func() string { return fmtInt(n) }())
}

func fmtInt(n int) string {
	if n == 0 {
		return "0"
	}
	var digits []byte
	for n > 0 {
		digits = append([]byte{byte('0' + n%10)}, digits...)
		n /= 10
	}
	return string(digits)
}

// steps replies with each step's tool calls in turn, then says text.
func steps(text string, script ...[]models.ToolCall) reply {
	return func(req models.Request) (models.Completion, error) {
		done := 0
		for _, m := range req.Messages {
			if m.Role == models.RoleAssistant && len(m.ToolCalls) > 0 {
				done++
			}
		}
		if done < len(script) {
			return models.Completion{Text: "Working.", Usage: usage(), ToolCalls: script[done]}, nil
		}
		return models.Completion{Text: text, FinishReason: models.FinishStop, Usage: usage()}, nil
	}
}

type approver func(*agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision

func approveAs(who string) approver {
	return func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approved: true, Approver: who}}
	}
}

type ran struct {
	mu    sync.Mutex
	calls []*agentosv1.ToolCallRequested
}

func (r *ran) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.calls)
}

// driveApproving runs a stream like drive, also answering approvals; answering nil never answers.
func driveApproving(stream grpc.BidiStreamingClient[agentosv1.AgentClientMessage, agentosv1.AgentEvent], answer approver, tool func(*agentosv1.ToolCallRequested) (string, error)) (outcome, []*agentosv1.ApprovalRequired, *ran) {
	var out outcome
	var asked []*agentosv1.ApprovalRequired
	executed := &ran{}
	var sendMu sync.Mutex
	send := func(m *agentosv1.AgentClientMessage) {
		sendMu.Lock()
		defer sendMu.Unlock()
		_ = stream.Send(m)
	}
	for {
		event, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return out, asked, executed
		}
		if err != nil {
			out.err = err
			return out, asked, executed
		}
		out.events = append(out.events, event)
		switch e := event.GetEvent().(type) {
		case *agentosv1.AgentEvent_Approval:
			asked = append(asked, e.Approval)
			if answer != nil {
				for _, d := range answer(e.Approval) {
					send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Approval{Approval: d}})
				}
			}
		case *agentosv1.AgentEvent_ToolCall:
			call := e.ToolCall
			executed.mu.Lock()
			executed.calls = append(executed.calls, call)
			executed.mu.Unlock()
			if tool == nil {
				continue
			}
			go func() {
				result := &agentosv1.ToolResult{CallId: call.GetCallId()}
				if output, err := tool(call); err != nil {
					result.Result = &agentosv1.ToolResult_Error{Error: err.Error()}
				} else {
					result.Result = &agentosv1.ToolResult_OutputJson{OutputJson: output}
				}
				send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_ToolResult{ToolResult: result}})
			}()
		case *agentosv1.AgentEvent_Completed:
			out.completed = e.Completed
		}
	}
}

func receipt(*agentosv1.ToolCallRequested) (string, error) {
	return `"tx-8812"`, nil
}

func lastToolText(req models.Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == models.RoleTool {
			return req.Messages[i].Text()
		}
	}
	return ""
}

func TestApprovedPaymentRunsOnceAndIsRecorded(t *testing.T) {
	h := newHarness(t, steps("Sent.", []models.ToolCall{pay("Ada", 5000)}), say("unused"))
	log := withActions(t, h)

	out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay Ada"), approveAs("ops@bank"), receipt)

	if out.completed == nil || out.completed.GetText() != "Sent." {
		t.Fatalf("out = %+v", out)
	}
	if len(asked) != 1 || asked[0].GetSummary() != `send_money(amount=5000, to="Ada")` || asked[0].GetAmount() != 5000 ||
		asked[0].GetCanApproveForRun() || asked[0].GetRepeat() || asked[0].GetEffects()[0] != agentosv1.Effect_EFFECT_MONEY {
		t.Fatalf("asked = %v", asked)
	}
	if executed.count() != 1 {
		t.Fatalf("ran %d times", executed.count())
	}
	call := executed.calls[0]
	got := recorded(t, log, out.completed.GetRunId())
	if len(got) != 1 {
		t.Fatalf("recorded %d actions", len(got))
	}
	a := got[0]
	if a.ID != asked[0].GetApprovalId() || a.ID != call.GetActionId() || a.IdempotencyKey != call.GetIdempotencyKey() ||
		a.Status != actions.Done || a.Approver != "ops@bank" || a.Output != `"tx-8812"` || a.User != "u1" || a.Thread != "t1" ||
		*a.Amount != 5000 || a.DecidedMS == 0 || a.StartedMS == 0 || a.FinishedMS == 0 || a.ArgumentsHash == "" {
		t.Fatalf("action = %+v", a)
	}
}

func TestRejectedOrUnansweredDoesNothing(t *testing.T) {
	cases := map[string]struct {
		answer approver
		wait   int32
		status actions.Status
		told   string
	}{
		"rejected": {func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
			return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Reason: "too much", Approver: "dare"}}
		}, 0, actions.Rejected, "it was declined: too much. Do not try it again"},
		"no answer": {nil, 1, actions.Expired, "did not answer in time"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t, steps("I did not send it.", []models.ToolCall{pay("Ada", 5000)}), say("unused"))
			log := withActions(t, h)
			a := bankAgent(moneyOptions{approval: true})
			if c.wait > 0 {
				a.Limits = &agentosv1.AgentLimits{ApprovalTimeoutSeconds: &c.wait}
			}

			out, _, executed := driveApproving(start(t, t.Context(), h, a, "Pay Ada"), c.answer, receipt)

			if out.completed == nil || executed.count() != 0 {
				t.Fatalf("out = %+v, ran %d", out, executed.count())
			}
			got := recorded(t, log, out.completed.GetRunId())
			if len(got) != 1 || got[0].Status != c.status {
				t.Fatalf("recorded = %+v", got)
			}
			seen := h.alpha.requests()
			if told := lastToolText(seen[len(seen)-1]); !strings.Contains(told, c.told) || !strings.Contains(told, "Nothing was done") {
				t.Fatalf("model was told %q", told)
			}
		})
	}
}

func TestWaitingForApprovalDoesNotUseTheRunsTime(t *testing.T) {
	h := newHarness(t, steps("Sent.", []models.ToolCall{pay("Ada", 5000)}), say("unused"))
	withActions(t, h)
	a := bankAgent(moneyOptions{approval: true})
	one := 1.0
	a.Limits = &agentosv1.AgentLimits{TimeoutSeconds: &one}
	slow := func(r *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		time.Sleep(1500 * time.Millisecond)
		return approveAs("dare")(r)
	}

	out, _, executed := driveApproving(start(t, t.Context(), h, a, "Pay Ada"), slow, receipt)

	if out.err != nil || out.completed.GetText() != "Sent." || executed.count() != 1 {
		t.Fatalf("out = %+v", out)
	}
}

func TestLimitsRefuseBeforeAskingAndCallsRunOneAtATime(t *testing.T) {
	maxAmount, maxTotal := 10_000.0, 8_000.0
	h := newHarness(t, steps("Done.",
		[]models.ToolCall{pay("Big", 20_000), pay("Ada", 5000), pay("Bola", 5000)},
	), say("unused"))
	log := withActions(t, h)
	var asking atomic.Int32
	answer := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		asking.Add(1)
		return approveAs("dare")(a)
	}

	out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true, maxAmount: &maxAmount, maxTotal: &maxTotal}), "Pay"), answer, receipt)

	if out.completed == nil || len(asked) != 1 || executed.count() != 1 {
		t.Fatalf("asked %d, ran %d, out %+v", len(asked), executed.count(), out)
	}
	got := recorded(t, log, out.completed.GetRunId())
	if len(got) != 3 {
		t.Fatalf("recorded %d", len(got))
	}
	statuses := map[string]actions.Status{}
	for _, a := range got {
		statuses[a.Arguments] = a.Status
	}
	if statuses[`{"to":"Big","amount":20000}`] != actions.Refused || statuses[`{"to":"Ada","amount":5000}`] != actions.Done ||
		statuses[`{"to":"Bola","amount":5000}`] != actions.Refused {
		t.Fatalf("statuses = %v", statuses)
	}
}

func TestRepeatsNeedConfirmation(t *testing.T) {
	for _, confirm := range []bool{false, true} {
		h := newHarness(t, steps("Done.", []models.ToolCall{pay("Ada", 5000)}, []models.ToolCall{pay("Ada", 5000)}), say("unused"))
		log := withActions(t, h)
		answer := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
			return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approved: true, Approver: "dare", ConfirmRepeat: confirm && a.GetRepeat()}}
		}

		out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay"), answer, receipt)

		if len(asked) != 2 || asked[0].GetRepeat() || !asked[1].GetRepeat() {
			t.Fatalf("asked = %v", asked)
		}
		want := 1
		if confirm {
			want = 2
		}
		if executed.count() != want {
			t.Fatalf("confirm=%v: ran %d times", confirm, executed.count())
		}
		var repeats []actions.Action
		for _, a := range recorded(t, log, out.completed.GetRunId()) {
			if a.Repeat {
				repeats = append(repeats, a)
			}
		}
		if len(repeats) != 1 || (repeats[0].Status == actions.Done) != confirm {
			t.Fatalf("confirm=%v: repeats = %+v", confirm, repeats)
		}
	}
}

func TestDoubleAndLateAnswersAreIgnored(t *testing.T) {
	h := newHarness(t, steps("Sent.", []models.ToolCall{pay("Ada", 5000)}), say("unused"))
	withActions(t, h)
	twice := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		d := &agentosv1.ApprovalDecision{ApprovalId: a.GetApprovalId(), Approved: true, Approver: "dare"}
		stray := &agentosv1.ApprovalDecision{ApprovalId: "act_made_up", Approved: true}
		return []*agentosv1.ApprovalDecision{d, d, stray}
	}

	out, _, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay"), twice, receipt)

	if out.err != nil || executed.count() != 1 {
		t.Fatalf("ran %d times, err %v", executed.count(), out.err)
	}
}

func TestLostResultIsRecordedAsUnknown(t *testing.T) {
	old := toolTimeout
	toolTimeout = 200 * time.Millisecond
	t.Cleanup(func() { toolTimeout = old })
	h := newHarness(t, steps("I am not sure it went through.", []models.ToolCall{pay("Ada", 5000)}), say("unused"))
	log := withActions(t, h)

	out, _, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay"), approveAs("dare"), nil)

	if out.completed == nil || executed.count() != 1 {
		t.Fatalf("out = %+v", out)
	}
	got := recorded(t, log, out.completed.GetRunId())
	if got[0].Status != actions.Unknown || !strings.Contains(got[0].Reason, "did not answer in time") {
		t.Fatalf("action = %+v", got[0])
	}
	seen := h.alpha.requests()
	if told := lastToolText(seen[len(seen)-1]); !strings.Contains(told, "may or may not have happened") {
		t.Fatalf("model was told %q", told)
	}
}

func TestFailedToolMayHaveHappened(t *testing.T) {
	h := newHarness(t, steps("It failed.", []models.ToolCall{pay("Ada", 5000)}), say("unused"))
	log := withActions(t, h)
	broken := func(*agentosv1.ToolCallRequested) (string, error) { return "", errBankDown }

	out, _, _ := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay"), approveAs("dare"), broken)

	got := recorded(t, log, out.completed.GetRunId())
	if got[0].Status != actions.Failed || got[0].Error != "bank timed out" {
		t.Fatalf("action = %+v", got[0])
	}
	seen := h.alpha.requests()
	if told := lastToolText(seen[len(seen)-1]); !strings.Contains(told, "bank timed out") || !strings.Contains(told, "may or may not") {
		t.Fatalf("model was told %q", told)
	}
}

type bankError string

func (e bankError) Error() string { return string(e) }

const errBankDown = bankError("bank timed out")

func TestApprovalForTheRunIsNeverForMoney(t *testing.T) {
	for _, money := range []bool{false, true} {
		effects := []agentosv1.Effect{agentosv1.Effect_EFFECT_MESSAGES}
		if money {
			effects = []agentosv1.Effect{agentosv1.Effect_EFFECT_MONEY}
		}
		h := newHarness(t, steps("Done.", []models.ToolCall{pay("Ada", 1)}, []models.ToolCall{pay("Bola", 2)}), say("unused"))
		withActions(t, h)
		forRun := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
			return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approved: true, ForRun: true, Approver: "dare"}}
		}

		out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true, effects: effects}), "Go"), forRun, receipt)

		want := 1
		if money {
			want = 2
		}
		if out.err != nil || len(asked) != want || executed.count() != 2 {
			t.Fatalf("money=%v: asked %d, ran %d, err %v", money, len(asked), executed.count(), out.err)
		}
	}
}

func TestAllReadingIsApprovedAtOnceAndNothingElse(t *testing.T) {
	h := newHarness(t, steps("Done.",
		[]models.ToolCall{call("a1", "shop__list_projects", map[string]any{"id": "p1"})},
		[]models.ToolCall{call("a2", "shop__list_domains", map[string]any{"id": "p1"})},
		[]models.ToolCall{call("a3", "shop__create_project", map[string]any{"id": "p2"})}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := hostingAgent(t, &agentosv1.McpServer{AlwaysShowTheseTools: []string{"list_projects", "list_domains", "create_project"}})
	agent.Tools[len(agent.Tools)-1].GetMcp().Url = hostingServerWithReaders(t, "list_projects", "list_domains")
	answer := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approved: true, AllReading: true, Approver: "dare"}}
	}

	for _, want := range [][]string{{"shop__list_projects", "shop__create_project"}, {"shop__create_project"}} {
		out, asked, _ := driveApproving(startIn(t, t.Context(), h, agent, "Go", "chat-1"), answer, receipt)
		var names []string
		for _, a := range asked {
			names = append(names, a.GetTool())
			if reads := a.GetReadsFrom(); (reads == "Shop") != (a.GetTool() == "shop__list_projects") {
				t.Errorf("%s reads from %q", a.GetTool(), reads)
			}
		}
		if out.err != nil || !slices.Equal(names, want) {
			t.Fatalf("asked %v, want %v, err %v", names, want, out.err)
		}
		h.alpha.reply = steps("Done.",
			[]models.ToolCall{call("b1", "shop__list_domains", map[string]any{"id": "p3"})},
			[]models.ToolCall{call("b2", "shop__create_project", map[string]any{"id": "p4"})})
	}
}

func TestToolsWithEffectsAreRecordedWithoutAsking(t *testing.T) {
	h := newHarness(t, steps("Posted.", []models.ToolCall{{ID: "m1", Name: "send_money", Arguments: `{"to":"team","amount":0}`}}), say("unused"))
	log := withActions(t, h)
	a := bankAgent(moneyOptions{effects: []agentosv1.Effect{agentosv1.Effect_EFFECT_NETWORK}})

	out, asked, executed := driveApproving(start(t, t.Context(), h, a, "Post"), nil, receipt)

	got := recorded(t, log, out.completed.GetRunId())
	if len(asked) != 0 || executed.count() != 1 || len(got) != 1 || got[0].Status != actions.Done || got[0].Effects[0] != "network" {
		t.Fatalf("asked %d, ran %d, recorded %+v", len(asked), executed.count(), got)
	}
}

func TestTooManyApprovalsAreRefused(t *testing.T) {
	old := maxApprovalsPerRun
	maxApprovalsPerRun = 1
	t.Cleanup(func() { maxApprovalsPerRun = old })
	h := newHarness(t, steps("Done.", []models.ToolCall{pay("Ada", 1), pay("Bola", 2)}), say("unused"))
	log := withActions(t, h)

	out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Go"), approveAs("dare"), receipt)

	refused := 0
	for _, a := range recorded(t, log, out.completed.GetRunId()) {
		if a.Status == actions.Refused && strings.Contains(a.Reason, "already asked") {
			refused++
		}
	}
	if len(asked) != 1 || executed.count() != 1 || refused != 1 {
		t.Fatalf("asked %d, ran %d, refused %d", len(asked), executed.count(), refused)
	}
}

func TestSensitiveToolsNeedTheActionLog(t *testing.T) {
	h := newHarness(t, say("unused"), say("unused"))

	out, _, _ := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay"), nil, nil)

	if reason(out.err) != "actions_unavailable" {
		t.Fatalf("err = %v", out.err)
	}
}

func TestBadSensitiveToolsAreRefused(t *testing.T) {
	h := newHarness(t, say("unused"), say("unused"))
	withActions(t, h)
	tooLong, zero := int32(4000), int32(0)
	limit := 5.0
	cases := map[string]func(*agentosv1.AgentSpec){
		"money without approval": func(a *agentosv1.AgentSpec) { a.Tools[0].RequiresApproval = false },
		"amount not a number": func(a *agentosv1.AgentSpec) {
			a.Tools[0].ParametersJson = `{"type":"object","properties":{"to":{"type":"string"},"amount":{"type":"string"}},"required":["to","amount"]}`
		},
		"amount not required": func(a *agentosv1.AgentSpec) {
			a.Tools[0].ParametersJson = `{"type":"object","properties":{"to":{"type":"string"},"amount":{"type":"number"}}}`
		},
		"limit without amount": func(a *agentosv1.AgentSpec) {
			a.Tools[0].Limits = &agentosv1.ToolLimits{MaxAmount: &limit}
		},
		"approval wait too long": func(a *agentosv1.AgentSpec) { a.Limits = &agentosv1.AgentLimits{ApprovalTimeoutSeconds: &tooLong} },
		"approval wait zero":     func(a *agentosv1.AgentSpec) { a.Limits = &agentosv1.AgentLimits{ApprovalTimeoutSeconds: &zero} },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			a := bankAgent(moneyOptions{approval: true})
			change(a)
			out, _, _ := driveApproving(start(t, t.Context(), h, a, "Pay"), nil, nil)
			if reason(out.err) != "invalid_request" {
				t.Fatalf("err = %v", out.err)
			}
		})
	}
}

func TestANoIsRememberedForTheWholeRun(t *testing.T) {
	again := []models.ToolCall{{ID: "m2", Name: "send_money", Arguments: `{ "amount": 5, "to": "Ada" }`}}
	other := []models.ToolCall{pay("Bola", 6)}
	h := newHarness(t, steps("I could not pay.", []models.ToolCall{pay("Ada", 5)}, again, other), say("unused"))
	log := withActions(t, h)
	no := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approver: "dare"}}
	}
	out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay"), no, receipt)
	if out.err != nil || executed.count() != 0 {
		t.Fatalf("err %v, ran %d", out.err, executed.count())
	}
	if len(asked) != 2 || asked[1].GetSummary() == asked[0].GetSummary() {
		t.Fatalf("asked %d times; want Ada once and Bola once: %v", len(asked), asked)
	}
	got := recorded(t, log, out.completed.GetRunId())
	refused := slices.IndexFunc(got, func(a actions.Action) bool { return a.Status == actions.Refused })
	if len(got) != 3 || refused < 0 || !strings.Contains(got[refused].Reason, "already declined") || !strings.Contains(got[refused].Arguments, "Ada") {
		t.Errorf("recorded = %+v", got)
	}

	h = newHarness(t, steps("I could not pay.", []models.ToolCall{pay("Ada", 5)}, other), say("unused"))
	withActions(t, h)
	noForRun := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), ForRun: true, Approver: "dare"}}
	}
	_, asked, _ = driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay"), noForRun, receipt)
	seen := h.alpha.requests()
	if len(asked) != 1 || !strings.Contains(lastToolText(seen[len(seen)-1]), "every send_money call was declined") {
		t.Errorf("a no for the run: asked %d, told %q", len(asked), lastToolText(seen[len(seen)-1]))
	}
}

func TestTheSameCallIsRecognisedHoweverItIsWritten(t *testing.T) {
	if canonical(`{ "to": "Ada", "amount": 12345678901234567890 }`) != `{"amount":12345678901234567890,"to":"Ada"}` {
		t.Errorf("canonical = %s", canonical(`{ "to": "Ada", "amount": 12345678901234567890 }`))
	}
}
