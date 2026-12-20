package agents

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

type tasks []map[string]any

func planCall(id string, list tasks) []models.ToolCall {
	return []models.ToolCall{call(id, makePlan, map[string]any{"tasks": list})}
}

func decide(id string, arguments map[string]any) []models.ToolCall {
	return []models.ToolCall{call(id, decidePlan, arguments)}
}

func sinceThePersonWrote(req models.Request) int {
	done := 0
	for _, m := range req.Messages {
		switch {
		case m.Role == models.RoleUser && !strings.HasPrefix(m.Text(), planNoteStart):
			done = 0
		case m.Role == models.RoleAssistant && len(m.ToolCalls) > 0:
			done++
		}
	}
	return done
}

func planner(end string, first ...[]models.ToolCall) reply {
	return func(req models.Request) (models.Completion, error) {
		done := sinceThePersonWrote(req)
		if done < len(first) {
			return models.Completion{Usage: usage(), ToolCalls: first[done]}, nil
		}
		last := ""
		if texts := toolTexts(req); len(texts) > 0 {
			last = texts[len(texts)-1]
		}
		if strings.Contains(last, "then call next_result") {
			return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{collect("n" + string(rune('a'+done)))}}, nil
		}
		return models.Completion{Text: end, FinishReason: models.FinishStop, Usage: usage()}, nil
	}
}

type briefs struct {
	mu   sync.Mutex
	seen []string
}

func (b *briefs) add(text string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.seen = append(b.seen, text)
}

func (b *briefs) about(start string) []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, s := range b.seen {
		if strings.HasPrefix(s, start) {
			out = append(out, s)
		}
	}
	return out
}

func crew(b *briefs, answers map[string]reply) reply {
	return func(req models.Request) (models.Completion, error) {
		text := req.Messages[1].Text()
		if len(req.Messages) == 2 {
			b.add(text)
		}
		for start, answer := range answers {
			if strings.HasPrefix(text, start) {
				return answer(req)
			}
		}
		return say("DONE: ok")(req)
	}
}

func finalPlan(out outcome) map[int32]*agentosv1.PlanTask {
	got := map[int32]*agentosv1.PlanTask{}
	for _, e := range out.events {
		for _, t := range e.GetPlan().GetTasks() {
			got[t.GetId()] = t
		}
	}
	return got
}

func lastPause(out outcome) string {
	why := ""
	for _, e := range out.events {
		if p := e.GetPlan(); p != nil {
			why = p.GetPaused()
		}
	}
	return why
}

const (
	statusDone    = agentosv1.PlanTaskStatus_PLAN_TASK_STATUS_DONE
	statusFailed  = agentosv1.PlanTaskStatus_PLAN_TASK_STATUS_FAILED
	statusSkipped = agentosv1.PlanTaskStatus_PLAN_TASK_STATUS_SKIPPED
)

func TestAPlanKeepsTheOrderAndRunsTheRestTogether(t *testing.T) {
	both := make(chan struct{}, 2)
	together := func(answer string) reply {
		return func(req models.Request) (models.Completion, error) {
			both <- struct{}{}
			deadline := time.After(5 * time.Second)
			for len(both) < 2 {
				select {
				case <-deadline:
					return models.Completion{}, errors.New("the independent tasks did not run together")
				case <-time.After(time.Millisecond):
				}
			}
			return say(answer)(req)
		}
	}
	b := &briefs{}
	replies := leadOrCrewAgent(planner("All done.", planCall("p", tasks{
		{"id": 1, "label": "Site", "task": "check the site"},
		{"id": 2, "label": "Issues", "task": "list the issues"},
		{"id": 3, "label": "Note", "task": "write the note", "after": []int{1, 2}},
	})), crew(b, map[string]reply{"check the site": together("DONE: the site is slow"), "list the issues": together("**DONE:** 7 issues")}))
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Site, issues, then a note"), nil)
	if out.err != nil || out.completed.GetText() != "All done." {
		t.Fatalf("run = %v, %v", out.completed, out.err)
	}
	note := b.about("write the note")
	if len(note) != 1 || !strings.Contains(note[0], "Site: done. the site is slow") || !strings.Contains(note[0], "Issues: done. 7 issues") {
		t.Errorf("the note's task was told: %q", note)
	}
	for id, task := range finalPlan(out) {
		if task.GetStatus() != statusDone || task.GetResult() == "" {
			t.Errorf("task %d = %v", id, task)
		}
	}
}

func TestPlansThatCannotWorkAreSentBack(t *testing.T) {
	cases := map[string][]*planTask{
		"in a circle":    {{ID: 1, After: []int{2}}, {ID: 2, After: []int{1}}},
		"a circle":       {{ID: 1, After: []int{1}}},
		"does not exist": {{ID: 1, After: []int{9}}},
		"two tasks have": {{ID: 1}, {ID: 1}},
		"at most 20":     make([]*planTask, maxTasks+1),
	}
	for want, list := range cases {
		if err := checkTasks(list); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", want, err)
		}
	}
	if err := checkTasks([]*planTask{{ID: 2, After: []int{1}}, {ID: 1}}); err != nil {
		t.Error(err)
	}
}

func TestAFailedFixNeverSendsTheEmail(t *testing.T) {
	b := &briefs{}
	used := []string{}
	var mu sync.Mutex
	fails := func(req models.Request) (models.Completion, error) {
		mu.Lock()
		used = append(used, req.Model)
		mu.Unlock()
		return say("FAILED: the DNS is managed elsewhere")(req)
	}
	list := tasks{
		{"id": 1, "label": "Fix", "task": "fix the site"},
		{"id": 2, "label": "Note", "task": "write the note", "after": []int{1}},
		{"id": 3, "label": "Email", "task": "email the users", "after": []int{2}},
	}
	lead := planner("I could not fix it. What should I do?", planCall("p0", list), planCall("p", list),
		[]models.ToolCall{collect("n1")}, decide("d", map[string]any{"choice": "start", "task": 3}))
	replies := leadOrCrewAgent(lead, crew(b, map[string]reply{"fix the site": fails}))
	h := newHarnessWith(t, leadCatalog, replies, replies)
	withMemory(t, h, memory.Settings{})
	agent := agentSpec("lead", "weather")
	agent.Model, agent.Memory = models.AgentAlias, true
	out := drive(startIn(t, t.Context(), h, agent, "Fix my site, write a note, email my users", "t1"), nil)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if got := finalPlan(out); got[1].GetStatus() != statusFailed || got[2].GetStatus() != statusSkipped || got[3].GetStatus() != statusSkipped {
		t.Errorf("plan = %v", got)
	}
	if len(b.about("email")) != 0 || len(b.about("write")) != 0 || !strings.Contains(lastPause(out), "DNS") {
		t.Errorf("paused = %q; started %v", lastPause(out), b.seen)
	}
	if !slices.Equal(used, []string{"everyday", "strongest"}) {
		t.Errorf("the two tries used %v", used)
	}
	var told string
	for _, p := range []*fakeProvider{h.alpha, h.beta} {
		for _, req := range p.requests() {
			for _, m := range req.Messages {
				if m.ToolCallID == "d" {
					told = m.Text()
				}
				if m.ToolCallID == "p0" && !strings.Contains(m.Text(), "not started") {
					t.Errorf("the strongest model must check the plan first: %s", m.Text())
				}
			}
		}
	}
	if !strings.Contains(told, "the person has not answered yet") {
		t.Errorf("the model decided without the person: %q", told)
	}

	again := leadOrCrewAgent(planner("The note is written.", decide("d2", map[string]any{"choice": "start", "task": 2, "note": "say what you found"})), crew(b, nil))
	h.alpha.reply, h.beta.reply = again, again
	out = drive(startIn(t, t.Context(), h, agent, "Write the note with what you found", "t1"), nil)
	if out.err != nil {
		t.Fatal(out.err)
	}
	note := b.about("write the note")
	if len(note) != 1 || !strings.Contains(note[0], "Fix: NOT done. the DNS") || !strings.Contains(note[0], "The person says: say what you found") {
		t.Errorf("note = %q", note)
	}
	if len(b.about("email")) != 0 {
		t.Error("the email was sent without the person asking for it")
	}
}

func TestATaskThePersonDidThemselvesLetsTheRestStart(t *testing.T) {
	b := &briefs{}
	list := tasks{
		{"id": 1, "label": "Fix", "task": "fix the domain"},
		{"id": 2, "label": "Email", "task": "email the users", "after": []int{1}},
	}
	lead := planner("I could not fix it.", planCall("p", list), []models.ToolCall{collect("n1")}, decide("d", map[string]any{"choice": "done", "task": 1}))
	replies := leadOrCrewAgent(lead, crew(b, map[string]reply{"fix the domain": say("FAILED: another company has it")}))
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	withMemory(t, h, memory.Settings{})
	agent := agentSpec("lead", "weather")
	agent.Memory = true
	out := drive(startIn(t, t.Context(), h, agent, "Fix it, then email my users", "t1"), nil)
	if got := finalPlan(out); out.err != nil || got[1].GetStatus() != statusFailed || len(b.about("email")) != 0 {
		t.Fatalf("err %v, plan = %v; the agent may not say itself that the person did it", out.err, got)
	}

	var refused string
	after := planner("All done.", decide("c", map[string]any{"choice": "continue"}), decide("d2", map[string]any{"choice": "done", "task": 1, "note": "I changed it at the registrar"}))
	replies = leadOrCrewAgent(func(req models.Request) (models.Completion, error) {
		for _, m := range req.Messages {
			if m.ToolCallID == "c" {
				refused = m.Text()
			}
		}
		return after(req)
	}, crew(b, nil))
	h.alpha.reply, h.beta.reply = replies, replies
	out = drive(startIn(t, t.Context(), h, agent, "I fixed the domain myself, carry on", "t1"), nil)
	if !strings.Contains(refused, "nothing to continue") || !strings.Contains(refused, "1 failed: Fix") {
		t.Errorf("continue with nothing waiting answered %q", refused)
	}
	if got := finalPlan(out); out.err != nil || got[1].GetStatus() != statusDone || got[2].GetStatus() != statusDone {
		t.Errorf("err %v, plan = %v", out.err, got)
	}
	if email := b.about("email the users"); len(email) != 1 || !strings.Contains(email[0], "I changed it at the registrar") {
		t.Errorf("the email's task was told %q", email)
	}
}

func TestATaskThePersonTurnedDownStaysOut(t *testing.T) {
	p := &taskPlan{Tasks: []*planTask{
		{ID: 1, Status: taskFailed},
		{ID: 2, Status: taskSkipped, Why: notWanted, After: []int{1}},
		{ID: 3, Status: taskSkipped, Why: "it needs something", After: []int{1}},
	}}
	p.reopen(1)
	if p.Tasks[1].Status != taskSkipped || p.Tasks[2].Status != taskWaiting {
		t.Errorf("tasks = %+v, %+v", p.Tasks[1], p.Tasks[2])
	}
}

func TestANoPausesThePlanAndIsNotTriedAgain(t *testing.T) {
	b := &briefs{}
	paid := func(req models.Request) (models.Completion, error) {
		return steps("DONE: it was declined", []models.ToolCall{pay("Ada", 5)})(req)
	}
	replies := leadOrCrewAgent(planner("You said no. What now?", planCall("p", tasks{
		{"id": 1, "label": "Pay", "task": "pay Ada"}, {"id": 2, "label": "Tell", "task": "tell Ada", "after": []int{1}}})),
		crew(b, map[string]reply{"pay Ada": paid}))
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	withActions(t, h)
	no := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		if a.GetTask() != "Pay" {
			t.Errorf("the approval does not say its task: %q", a.GetTask())
		}
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approver: "dare"}}
	}
	out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay Ada and tell her"), no, receipt)
	if out.err != nil || len(asked) != 1 || executed.count() != 0 {
		t.Fatalf("err %v, asked %d, ran %d", out.err, len(asked), executed.count())
	}
	if got := finalPlan(out); got[1].GetStatus() != statusFailed || got[2].GetStatus() != statusSkipped || !strings.Contains(lastPause(out), "said no") {
		t.Errorf("plan = %v, paused %q", got, lastPause(out))
	}
	if len(b.about("pay Ada")) != 1 || len(b.about("tell")) != 0 {
		t.Errorf("started %v", b.seen)
	}
}

func stoppedHalfway(t *testing.T, answersTool bool) (*harness, *agentosv1.AgentSpec, *briefs) {
	t.Helper()
	b := &briefs{}
	hang := make(chan struct{})
	crewAgent := func(req models.Request) (models.Completion, error) {
		if len(toolTexts(req)) == 0 {
			return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{pay("Ada", 5)}}, nil
		}
		close(hang)
		time.Sleep(300 * time.Millisecond)
		return models.Completion{}, errors.New("stopped")
	}
	replies := leadOrCrewAgent(planner("ok", planCall("p", tasks{
		{"id": 1, "label": "Pay", "task": "pay Ada"}, {"id": 2, "label": "Tell", "task": "tell Ada", "after": []int{1}}})),
		crew(b, map[string]reply{"pay Ada": crewAgent}))
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	withActions(t, h)
	withMemory(t, h, memory.Settings{})
	agent := bankAgent(moneyOptions{effects: []agentosv1.Effect{agentosv1.Effect_EFFECT_FILES}})
	agent.Memory = true
	ctx, cancel := context.WithCancel(t.Context())
	ran := make(chan struct{})
	tool := func(*agentosv1.ToolCallRequested) (string, error) {
		close(ran)
		if !answersTool {
			<-ctx.Done()
		}
		return `"tx-1"`, nil
	}
	go func() {
		<-ran
		if answersTool {
			<-hang
		} else {
			time.Sleep(50 * time.Millisecond)
		}
		cancel()
	}()
	driveApproving(startIn(t, ctx, h, agent, "Pay Ada and tell her", "t9"), nil, tool)
	for range 200 {
		if h.module.running.Load() == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	return h, agent, b
}

func TestAfterARestartWhatWasDoneIsNotRepeated(t *testing.T) {
	h, agent, b := stoppedHalfway(t, true)
	crewAgent := func(req models.Request) (models.Completion, error) {
		return steps("DONE: paid", []models.ToolCall{pay("Ada", 5)})(req)
	}
	replies := leadOrCrewAgent(planner("All done.", decide("c", map[string]any{"choice": "continue"})), crew(b, map[string]reply{"pay Ada": crewAgent}))
	h.alpha.reply, h.beta.reply = replies, replies
	out, _, executed := driveApproving(startIn(t, t.Context(), h, agent, "Continue", "t9"), nil, receipt)
	if out.err != nil || executed.count() != 0 {
		t.Fatalf("err %v; the payment ran %d more times", out.err, executed.count())
	}
	if got := finalPlan(out); got[1].GetStatus() != statusDone || got[2].GetStatus() != statusDone {
		t.Errorf("plan = %v", got)
	}
	if got := b.about("pay Ada"); len(got) != 2 || !strings.Contains(got[1], "do not repeat what was done") {
		t.Errorf("the second try was told %q", got)
	}
}

func TestAfterARestartAnUncertainChangeIsAskedAbout(t *testing.T) {
	h, agent, b := stoppedHalfway(t, false)
	started := len(b.seen)
	replies := leadOrCrewAgent(planner("I don't know whether Ada was paid. Shall I?", decide("c", map[string]any{"choice": "continue"})), crew(b, nil))
	h.alpha.reply, h.beta.reply = replies, replies
	out, _, executed := driveApproving(startIn(t, t.Context(), h, agent, "Continue", "t9"), nil, receipt)
	if out.err != nil || executed.count() != 0 || len(b.seen) != started {
		t.Fatalf("err %v, ran %d, started %v", out.err, executed.count(), b.seen[started:])
	}
	replies = leadOrCrewAgent(planner("Done.", decide("s", map[string]any{"choice": "retry", "task": 1})), crew(b, nil))
	h.alpha.reply, h.beta.reply = replies, replies
	out, _, _ = driveApproving(startIn(t, t.Context(), h, agent, "Yes, it was not paid", "t9"), nil, receipt)
	if got := finalPlan(out); out.err != nil || got[1].GetStatus() != statusDone || got[2].GetStatus() != statusDone {
		t.Errorf("err %v, plan = %v", out.err, got)
	}
}

func TestAConditionIsDecidedBeforeTheTaskStarts(t *testing.T) {
	for choice, want := range map[string]agentosv1.PlanTaskStatus{"start": statusDone, "skip": statusSkipped} {
		b := &briefs{}
		replies := leadOrCrewAgent(planner("ok", planCall("p", tasks{
			{"id": 1, "label": "Check", "task": "check the site"},
			{"id": 2, "label": "Fix", "task": "fix the site", "after": []int{1}, "only_if": "the site is down"}}),
			[]models.ToolCall{collect("n1")}, decide("d", map[string]any{"choice": choice, "task": 2})), crew(b, nil))
		h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
		out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Check, and fix if down"), nil)
		if got := finalPlan(out); out.err != nil || got[2].GetStatus() != want {
			t.Errorf("%s: err %v, plan = %v", choice, out.err, got)
		}
	}
}

func TestAModelThatStopsEarlyIsSentBackToItsPlan(t *testing.T) {
	b := &briefs{}
	lead := func(req models.Request) (models.Completion, error) {
		switch done := sinceThePersonWrote(req); {
		case done == 0:
			return models.Completion{Usage: usage(), ToolCalls: planCall("p", tasks{{"id": 1, "label": "A", "task": "a"}, {"id": 2, "label": "B", "task": "b", "after": []int{1}}})[0:1]}, nil
		case !strings.HasPrefix(req.Messages[len(req.Messages)-1].Text(), planNoteStart) && done == 1:
			return say("All finished!")(req)
		default:
			return planner("Really finished.", nil, nil)(req)
		}
	}
	slow := func(req models.Request) (models.Completion, error) {
		time.Sleep(50 * time.Millisecond)
		return say("DONE: ok")(req)
	}
	replies := leadOrCrewAgent(func(req models.Request) (models.Completion, error) {
		c, err := lead(req)
		if err == nil && c.Text == "" && len(c.ToolCalls) == 0 {
			c.ToolCalls = []models.ToolCall{collect("x")}
		}
		return c, err
	}, crew(b, map[string]reply{"a": slow, "b": slow}))
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "A then B"), nil)
	if got := finalPlan(out); out.err != nil || got[2].GetStatus() != statusDone {
		t.Errorf("err %v, plan = %v", out.err, got)
	}
}

func TestAMessageToManyPeopleAlwaysNeedsItsOwnYes(t *testing.T) {
	email := tool{def: models.ToolDef{Name: "email"}, effects: []string{"messages"}}
	list := func(n int) string {
		out, _ := json.Marshal(map[string]any{"to": slices.Repeat([]string{"a@b.test"}, n)})
		return string(out)
	}
	if got := email.people(list(4312)); got != 4312 {
		t.Errorf("people = %d", got)
	}
	if got := email.warning(list(4312), nil); got != "This sends a message to 4,312 people and can't be taken back." {
		t.Errorf("warning = %q", got)
	}
	service := tool{server: "mail", original: "send", def: models.ToolDef{Name: "mail__send"}}
	if service.people(`{"userIds":["1","2"],"tags":["a","b","c"]}`) != 2 || service.people(`{"to":"a@b.test, c@d.test"}`) != 2 {
		t.Error("a service's recipients were not counted")
	}
	if (tool{}).people(list(50)) != 0 {
		t.Error("a tool that messages nobody has no recipients")
	}

	send := func(id string) []models.ToolCall {
		return []models.ToolCall{call(id, "email_all", map[string]any{"to": slices.Repeat([]string{"a@b.test"}, 12), "text": id})}
	}
	h := newHarness(t, steps("Sent.", send("one"), send("two")), say("unused"))
	withActions(t, h)
	agent := agentSpec("mailer")
	agent.Tools = append(agent.Tools, &agentosv1.ToolSpec{Name: "email_all", Description: "Email people.", ParametersJson: `{"type":"object"}`,
		Effects: []agentosv1.Effect{agentosv1.Effect_EFFECT_MESSAGES}, Kind: &agentosv1.ToolSpec_Function{Function: &agentosv1.FunctionTool{}}})
	forAll := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		if a.GetCanApproveForRun() {
			t.Error("a message to many people was offered for the rest of the run")
		}
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approved: true, ForRun: true, Approver: "dare"}}
	}
	if out, asked, executed := driveApproving(start(t, t.Context(), h, agent, "Email all"), forAll, receipt); out.err != nil || len(asked) != 2 || executed.count() != 2 {
		t.Errorf("err %v, asked %d, ran %d", out.err, len(asked), executed.count())
	}
}

func TestABusyServiceGetsFewerCrewAgentsButNeverNone(t *testing.T) {
	team := newTeam(3)
	for range 3 {
		team.slots <- struct{}{}
	}
	if !team.narrow() || !team.narrow() || team.narrow() {
		t.Error("narrowed the wrong number of times")
	}
	for range 3 {
		team.leaveSlot()
	}
	if free := cap(team.slots) - len(team.slots); free != 1 {
		t.Errorf("%d may work at once, want 1", free)
	}
}

func TestAPlanGoesOnWhenAnotherModelStepsIn(t *testing.T) {
	b := &briefs{}
	lead := planner("All done.", planCall("p", tasks{
		{"id": 1, "label": "Check", "task": "check the site"}, {"id": 2, "label": "Fix", "task": "fix the site", "after": []int{1}}}))
	busy := leadOrCrewAgent(func(req models.Request) (models.Completion, error) {
		if sinceThePersonWrote(req) > 0 {
			return models.Completion{}, &models.Error{Code: models.CodeRateLimited, Provider: "alpha", Message: "busy", Retryable: true}
		}
		return lead(req)
	}, crew(b, map[string]reply{"check the site": func(req models.Request) (models.Completion, error) {
		time.Sleep(200 * time.Millisecond)
		return say("DONE: ok")(req)
	}}))
	before, after, _ := strings.Cut(crewAgentsCatalog, `model = "beta/m"`)
	catalog := before + `model = "beta/m"` + strings.Replace(after, `["tools", "crew_agents"]`, `["tools"]`, 1)
	h := newHarnessWith(t, catalog, busy, leadOrCrewAgent(lead, crew(b, nil)))
	out := drive(start(t, t.Context(), h, agentSpec("lead", "weather"), "Check and fix"), nil)
	if got := finalPlan(out); out.err != nil || got[2].GetStatus() != statusDone {
		t.Errorf("err %v, plan = %v", out.err, got)
	}
}

func TestTheLeadCannotJumpAheadOfItsPlan(t *testing.T) {
	b := &briefs{}
	slow := func(req models.Request) (models.Completion, error) {
		time.Sleep(100 * time.Millisecond)
		return say("DONE: ok")(req)
	}
	replies := leadOrCrewAgent(planner("ok", planCall("p", tasks{
		{"id": 1, "label": "Check", "task": "check the site"}, {"id": 2, "label": "Pay", "task": "pay Ada", "after": []int{1}}}),
		[]models.ToolCall{pay("Ada", 5)}), crew(b, map[string]reply{"check the site": slow}))
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	withActions(t, h)
	out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Check, then pay"), approveAs("dare"), receipt)
	if out.err != nil || len(asked) != 0 || executed.count() != 0 {
		t.Errorf("err %v, asked %d, paid %d times ahead of the plan", out.err, len(asked), executed.count())
	}
}

func TestTheLeadDoesNotRepeatWhatItsPlanDid(t *testing.T) {
	paid := func(req models.Request) (models.Completion, error) {
		return steps("DONE: paid", []models.ToolCall{pay("Ada", 5)})(req)
	}
	var told string
	lead := planner("ok", planCall("p", tasks{
		{"id": 1, "label": "Check", "task": "check the site"}, {"id": 2, "label": "Pay", "task": "pay Ada", "after": []int{1}}}),
		[]models.ToolCall{collect("n1")}, []models.ToolCall{collect("n2")}, []models.ToolCall{call("again", "send_money", map[string]any{"to": "Ada", "amount": 6})})
	replies := leadOrCrewAgent(func(req models.Request) (models.Completion, error) {
		for _, m := range req.Messages {
			if m.ToolCallID == "again" {
				told = m.Text()
			}
		}
		return lead(req)
	}, crew(&briefs{}, map[string]reply{"pay Ada": paid}))
	h := newHarnessWith(t, crewAgentsCatalog, replies, replies)
	withActions(t, h)
	out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Check, then pay"), approveAs("dare"), receipt)
	if out.err != nil || len(asked) != 1 || executed.count() != 1 {
		t.Errorf("err %v, asked %d, paid %d times", out.err, len(asked), executed.count())
	}
	if !strings.Contains(told, "do not do any of them again") {
		t.Errorf("the lead was told %q", told)
	}
}
