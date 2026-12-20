package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

// Bounds of a plan.
const (
	maxTasks      = 20
	mostTries     = 2
	maxTaskResult = 3000
	maxPlanNudges = 3
)

// planNoteStart opens the note that sends the model back to a plan it left unfinished.
const planNoteStart = "Your plan is not finished"

// taskNote asks a crew agent doing a plan's task to report in one fixed shape.
const taskNote = "\n\nYou do one task of a plan. Start your answer with DONE: or FAILED: in capitals. After DONE: say in a few short " +
	"lines what you did and the key facts the next task needs, without raw logs. Use FAILED: when you could not do the task, and say why. " +
	"Never say DONE: for something you did not do."

// askThePerson tells the model what to do after a pause.
const askThePerson = "The plan is paused. Do no more work now. Tell the person in plain words what happened and what is already done, " +
	"then ask what they want: try another way, carry on with what there is, or stop. After they answer, call decide_plan."

// notWanted is why a task the person turned down was skipped; it never starts again by itself.
const notWanted = "the person did not want it"

// nothingToContinue sends the model to the choice that fits when no task is waiting.
const nothingToContinue = "No task of the plan is waiting, so there is nothing to continue. Decide about one task instead: done when the " +
	"person did it themselves, retry to try it again, start to do a skipped task anyway; or stop. Do not do the plan's tasks yourself. The plan:\n"

// taskStatus is where a task stands; only the engine sets it.
type taskStatus string

// Task statuses, as the model reads them.
const (
	taskWaiting taskStatus = "waiting"
	taskWorking taskStatus = "working"
	taskDone    taskStatus = "done"
	taskFailed  taskStatus = "failed"
	taskDecide  taskStatus = "needs_decision"
	taskSkipped taskStatus = "skipped"
)

var protoStatus = map[taskStatus]agentosv1.PlanTaskStatus{
	taskWaiting: agentosv1.PlanTaskStatus_PLAN_TASK_STATUS_WAITING,
	taskWorking: agentosv1.PlanTaskStatus_PLAN_TASK_STATUS_WORKING,
	taskDone:    agentosv1.PlanTaskStatus_PLAN_TASK_STATUS_DONE,
	taskFailed:  agentosv1.PlanTaskStatus_PLAN_TASK_STATUS_FAILED,
	taskDecide:  agentosv1.PlanTaskStatus_PLAN_TASK_STATUS_NEEDS_DECISION,
	taskSkipped: agentosv1.PlanTaskStatus_PLAN_TASK_STATUS_SKIPPED,
}

// planTask is one task of a plan, as it is saved.
//
// Fields:
//
//	Allowed: Its condition holds, or the person chose to run it whatever happened before it.
//	Note: What to do differently, from the person.
//	Runs: The crew agents that worked on it, to find what they already changed.
type planTask struct {
	ID      int        `json:"id"`
	Label   string     `json:"label"`
	Task    string     `json:"task"`
	After   []int      `json:"after,omitempty"`
	OnlyIf  string     `json:"only_if,omitempty"`
	Status  taskStatus `json:"status"`
	Result  string     `json:"result,omitempty"`
	Why     string     `json:"why,omitempty"`
	Allowed bool       `json:"allowed,omitempty"`
	Note    string     `json:"note,omitempty"`
	Tries   int        `json:"tries,omitempty"`
	Runs    []string   `json:"runs,omitempty"`
}

// taskPlan is a plan and who runs it; every method works on a nil plan.
//
// Fields:
//
//	Paused: Why nothing new starts; empty while it runs.
//	heard: The person wrote after the pause, so the agent may decide.
//	active: This run works on it; false for an earlier plan nobody asked to continue yet.
type taskPlan struct {
	mu     sync.Mutex
	Tasks  []*planTask `json:"tasks"`
	Paused string      `json:"paused,omitempty"`
	heard  bool
	active bool
	lead   *run
	ctx    context.Context
	save   func([]byte)
}

// pastChange is a change already made for the plan, and its result when known.
type pastChange struct {
	run    string
	known  bool
	output string
}

// find returns a task by id; the caller holds the lock.
func (p *taskPlan) find(id int) *planTask {
	for _, t := range p.Tasks {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// checkTasks explains what is wrong with a plan, or returns nil.
func checkTasks(tasks []*planTask) error {
	if len(tasks) > maxTasks {
		return fmt.Errorf("a plan has at most %d tasks; join some of them", maxTasks)
	}
	left := map[int][]int{}
	for _, t := range tasks {
		if _, twice := left[t.ID]; twice {
			return fmt.Errorf("two tasks have the id %d; give each its own", t.ID)
		}
		left[t.ID] = t.After
	}
	for _, t := range tasks {
		for _, id := range t.After {
			if _, ok := left[id]; !ok {
				return fmt.Errorf("task %d waits for task %d, which does not exist", t.ID, id)
			}
		}
	}
	for len(left) > 0 {
		ready := 0
		for id, after := range left {
			if !slices.ContainsFunc(after, func(a int) bool { _, waits := left[a]; return waits }) {
				delete(left, id)
				ready++
			}
		}
		if ready == 0 {
			return errors.New("some tasks wait for each other in a circle, so none of them could ever start; fix after")
		}
	}
	return nil
}

// makePlan saves a plan and starts what can start. The strongest model checks a weaker model's plan first.
func (r *run) makePlan(ctx context.Context, arguments string) (any, error) {
	var in struct {
		Tasks []*planTask `json:"tasks"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return nil, errors.New("the plan could not be read")
	}
	before := r.s.tasks.Load()
	if why := before.blocked(); why != "" {
		return nil, errors.New(why)
	}
	for _, t := range in.Tasks {
		t.Status, t.Label = taskWaiting, clean(strings.Join(strings.Fields(t.Label), " "), maxLabel)
	}
	tasks := before.merged(in.Tasks)
	if err := checkTasks(tasks); err != nil {
		return nil, err
	}
	if len(tasks) == 1 {
		return nil, errors.New("this is one task, so it needs no plan; do it yourself")
	}
	if stronger := r.strongerLead(); stronger != "" {
		r.takeLead()
		return map[string]string{"status": "not started", "note": "You lead from here. Check this plan against the person's request: is every task " +
			"there, is the order right, does anything risky wait for what it depends on? Then call make_plan with the right plan to start it."}, nil
	}
	r.takeLead()
	if before.running() {
		before.mu.Lock()
		before.Tasks = tasks
		before.mu.Unlock()
		before.advance()
		return r.withPlan(map[string]any{}), nil
	}
	p := &taskPlan{Tasks: tasks, active: true, lead: r, ctx: ctx, save: before.saver()}
	r.s.tasks.Store(p)
	r.log.Info("plan started", "tasks", len(tasks))
	p.advance()
	return r.withPlan(map[string]any{}), nil
}

// merged joins a changed plan with the one running: tasks working or finished stay as they are.
func (p *taskPlan) merged(changed []*planTask) []*planTask {
	if !p.running() {
		return changed
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	var kept []*planTask
	for _, t := range p.Tasks {
		if t.Status == taskWorking || t.Status == taskDone {
			kept = append(kept, t)
		}
	}
	for _, t := range changed {
		if !slices.ContainsFunc(kept, func(k *planTask) bool { return k.ID == t.ID }) {
			kept = append(kept, t)
		}
	}
	slices.SortStableFunc(kept, func(a, b *planTask) int { return a.ID - b.ID })
	return kept
}

// saver returns how the plan is saved; nil when the agent has no memory.
func (p *taskPlan) saver() func([]byte) {
	if p == nil {
		return nil
	}
	return p.save
}

// strongerLead names the strongest model when it is not the one answering now, or "".
func (r *run) strongerLead() string {
	if r.leading || r.spec.model != models.AgentAlias {
		return ""
	}
	routes, err := r.service.Router().Plan(models.LeadAlias, models.Needs{Tools: true, Priced: r.s.maxCost > 0}, nil, false)
	if err != nil || len(routes) == 0 {
		return ""
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if routes[0].Model == r.model {
		return ""
	}
	return routes[0].Model
}

// running reports whether this run works on the plan.
func (p *taskPlan) running() bool {
	if p == nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.active
}

// blocked says why nothing may start or change until the person answers, or "".
func (p *taskPlan) blocked() string {
	if p == nil {
		return ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.active && p.Paused != "" {
		if p.heard {
			return "The plan is paused: " + p.Paused + ". Call decide_plan with what the person chose first."
		}
		return "The plan is paused: " + p.Paused + ". " + askThePerson
	}
	return ""
}

// hear notes that the person wrote, so the agent may decide about a paused plan.
func (p *taskPlan) hear() {
	if p == nil {
		return
	}
	p.mu.Lock()
	p.heard = true
	p.mu.Unlock()
}

// pause stops anything new until the person answers.
func (p *taskPlan) pause(why string) {
	if !p.running() {
		return
	}
	p.mu.Lock()
	if p.Paused == "" {
		p.Paused, p.heard = why, false
		p.lead.log.Info("plan paused until the person answers", "why", why)
	}
	p.settle()
	p.mu.Unlock()
	p.changed()
}

// settle marks tasks that can no longer run because one they wait for did not work out. The caller holds the lock.
func (p *taskPlan) settle() {
	for again := true; again; {
		again = false
		for _, t := range p.Tasks {
			if (t.Status != taskWaiting && t.Status != taskDecide) || t.Allowed {
				continue
			}
			for _, id := range t.After {
				if b := p.find(id); b != nil && (b.Status == taskFailed || b.Status == taskSkipped) {
					t.Status, t.Why, again = taskSkipped, fmt.Sprintf("it needs %q, which was not done", b.Label), true
					break
				}
			}
		}
	}
}

// advance starts every task that waits for nothing more.
func (p *taskPlan) advance() {
	if !p.running() {
		return
	}
	if p.lead.ending(p.ctx) {
		p.changed()
		return
	}
	late := p.lead.tooLate()
	p.mu.Lock()
	p.settle()
	var start []*planTask
	for _, t := range p.Tasks {
		if p.Paused != "" || t.Status != taskWaiting || !p.ready(t) {
			continue
		}
		switch {
		case t.OnlyIf != "" && !t.Allowed:
			t.Status, t.Why = taskDecide, "it may start only if: "+t.OnlyIf
		case late != "":
			t.Why = late
		default:
			t.Status, t.Why = taskWorking, ""
			t.Tries++
			start = append(start, t)
		}
	}
	p.mu.Unlock()
	for _, t := range start {
		p.launch(t)
	}
	p.changed()
}

// ready reports whether everything a task waits for has ended. The caller holds the lock.
func (p *taskPlan) ready(t *planTask) bool {
	for _, id := range t.After {
		if b := p.find(id); b != nil && b.Status != taskDone && !(t.Allowed && (b.Status == taskFailed || b.Status == taskSkipped)) {
			return false
		}
	}
	return true
}

// launch gives a task to a crew agent: the stronger model on a second try.
func (p *taskPlan) launch(t *planTask) {
	r := p.lead
	sp, err := r.crewAgentSpec(nil, "")
	if err == nil {
		sp.instructions += taskNote
		p.mu.Lock()
		text, label, second := p.brief(t), t.Label, t.Tries > 1
		p.mu.Unlock()
		if second && sp.model == models.AgentAlias {
			sp.model = models.LeadAlias
		}
		var h *crewAgent
		if h, err = r.hire(p.ctx, sp, label, text, t.ID); err == nil {
			p.mu.Lock()
			t.Runs = append(t.Runs, h.run.id)
			p.mu.Unlock()
			return
		}
	}
	p.mu.Lock()
	t.Status, t.Why = taskWaiting, err.Error()
	p.mu.Unlock()
}

// brief writes what a crew agent needs to know: its task, the results it builds on, and what an
// earlier try left behind. The caller holds the lock.
func (p *taskPlan) brief(t *planTask) string {
	var b strings.Builder
	b.WriteString(t.Task)
	if len(t.After) > 0 {
		b.WriteString("\n\nWhat the tasks before this one reported:")
		for _, id := range t.After {
			if d := p.find(id); d != nil && d.Status == taskDone {
				fmt.Fprintf(&b, "\n- %s: done. %s", d.Label, d.Result)
			} else if d != nil {
				fmt.Fprintf(&b, "\n- %s: NOT done. %s", d.Label, d.Why)
			}
		}
	}
	if t.Note != "" {
		b.WriteString("\n\nThe person says: " + t.Note)
	}
	if t.Tries > 1 || len(t.Runs) > 0 {
		b.WriteString("\n\nAn earlier try stopped before it was finished")
		if t.Why != "" {
			b.WriteString(" (" + t.Why + ")")
		}
		b.WriteString(". Look at what is already there before you change anything, and do not repeat what was done.")
	}
	return b.String()
}

// taskEnded records how a plan's task ended and starts what it was holding up; it reports whether the
// task was started again, so its first ending is not shown to anyone.
func (r *run) taskEnded(h *crewAgent, status *crewAgentStatus, answer, why *string, code string) bool {
	p := r.s.tasks.Load()
	if h.task == 0 || !p.running() {
		return false
	}
	if *status == done {
		if failure, ok := reported(answer); ok {
			*status, *why = failed, failure
		}
	}
	closing := r.ending(p.ctx)
	p.mu.Lock()
	t := p.find(h.task)
	if t == nil {
		p.mu.Unlock()
		return false
	}
	again := false
	switch {
	case h.run.heldBack, closing && *status != done:
		t.Status, t.Why = taskWaiting, "it was stopped before it finished"
		*status = cancelled
	case *status == cancelled:
		t.Status, t.Why = taskSkipped, "you stopped it"
	case h.run.refused:
		*status = failed
		if *why == "" {
			*why = *answer
		}
		*why = "the person said no to one of its actions. " + *why
		t.Status, t.Why = taskFailed, clipResult(*why)
		p.stopFor(t)
	case *status == done:
		t.Status, t.Result, t.Why = taskDone, clipResult(*answer), ""
	case t.Tries < mostTries && code != string(models.CodeTimeout) && p.Paused == "":
		t.Status, t.Why, again = taskWaiting, clipResult(*why), true
		r.log.Info("a task failed and is tried once more with the strongest model", "task", t.ID, "why", *why)
	default:
		t.Status, t.Why = taskFailed, clipResult(*why)
		p.stopFor(t)
	}
	p.mu.Unlock()
	if again {
		p.retry(t)
		return true
	}
	p.advance()
	return false
}

// ending reports whether the run is over or about to be, so its tasks wait for another time.
func (r *run) ending(ctx context.Context) bool {
	r.team.mu.Lock()
	defer r.team.mu.Unlock()
	return r.team.closed || ctx.Err() != nil
}

// retry starts a failed task again, keeping the reason for its crew agent.
func (p *taskPlan) retry(t *planTask) {
	p.mu.Lock()
	t.Status = taskWorking
	t.Tries++
	p.mu.Unlock()
	p.launch(t)
	p.changed()
}

// stopFor pauses the plan because a task failed. The caller holds the lock.
func (p *taskPlan) stopFor(t *planTask) {
	if p.Paused == "" {
		p.Paused, p.heard = fmt.Sprintf("%q could not be done: %s", t.Label, t.Why), false
		p.lead.log.Info("plan paused until the person answers", "task", t.ID, "why", t.Why)
	}
}

// reported reads a crew agent's report, leaving only its words, and returns the reason when it failed.
func reported(answer *string) (string, bool) {
	text := strings.TrimLeft(*answer, "*_# \n")
	if rest, ok := strings.CutPrefix(text, "FAILED:"); ok {
		return strings.TrimLeft(rest, "*_ \n"), true
	}
	if rest, ok := strings.CutPrefix(text, "DONE:"); ok {
		*answer = strings.TrimLeft(rest, "*_ \n")
	}
	return "", false
}

// clipResult shortens what a task reported, saying so.
func clipResult(s string) string {
	s = strings.TrimSpace(s)
	if runes := []rune(s); len(runes) > maxTaskResult {
		return string(runes[:maxTaskResult]) + "… (shortened)"
	}
	return s
}

// decidePlan carries out a choice about the plan; after a pause only once the person answered.
func (r *run) decidePlan(ctx context.Context, arguments string) (any, error) {
	var in struct {
		Choice string `json:"choice"`
		Task   int    `json:"task"`
		Note   string `json:"note"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return nil, errors.New("the choice could not be read")
	}
	p := r.s.tasks.Load()
	if p == nil || len(p.Tasks) == 0 {
		return nil, errors.New("there is no plan; call make_plan for a request with several tasks")
	}
	p.mu.Lock()
	if p.Paused != "" && !p.heard {
		p.mu.Unlock()
		return nil, errors.New("the person has not answered yet. " + askThePerson)
	}
	t := p.find(in.Task)
	if t == nil && (in.Choice == "start" || in.Choice == "retry" || in.Choice == "skip" || in.Choice == "done") {
		p.mu.Unlock()
		return nil, fmt.Errorf("there is no task %d", in.Task)
	}
	if t != nil && (t.Status == taskWorking || t.Status == taskDone) && in.Choice != "continue" && in.Choice != "stop" {
		p.mu.Unlock()
		return nil, fmt.Errorf("task %d is already %s", t.ID, t.Status)
	}
	if in.Choice == "done" && !p.heard {
		p.mu.Unlock()
		return nil, errors.New("only the person can say they did a task themselves; to leave it out, use skip")
	}
	if in.Choice == "continue" && !p.left() {
		lines := strings.Join(p.lines(), "\n")
		p.mu.Unlock()
		return nil, errors.New(nothingToContinue + lines)
	}
	switch in.Choice {
	case "done":
		t.Status, t.Why, t.Result = taskDone, "", clipResult("The person says they did this themselves. "+in.Note)
		p.reopen(t.ID)
	case "start", "retry":
		t.Status, t.Allowed, t.Tries, t.Note = taskWaiting, true, 0, strings.TrimSpace(in.Note)
		if in.Choice == "retry" {
			p.reopen(t.ID)
		}
	case "skip":
		t.Status, t.Why, t.Allowed = taskSkipped, notWanted, false
	case "stop":
		for _, t := range p.Tasks {
			if t.Status == taskWaiting || t.Status == taskDecide || t.Status == taskFailed {
				t.Status, t.Why = taskSkipped, "the person stopped the plan"
			}
		}
	}
	p.Paused, p.active, p.lead, p.ctx = "", true, r, ctx
	p.mu.Unlock()
	r.log.Info("plan decision", "choice", in.Choice, "task", in.Task)
	r.takeLead()
	p.advance()
	return r.withPlan(map[string]any{}), nil
}

// reopen lets the tasks skipped because of one task run again after it. The caller holds the lock.
func (p *taskPlan) reopen(id int) {
	for _, t := range p.Tasks {
		if t.Status == taskSkipped && t.Why != notWanted && slices.Contains(t.After, id) {
			t.Status, t.Why = taskWaiting, ""
			p.reopen(t.ID)
		}
	}
}

// lines writes the plan for the model, one short line per task. The caller holds the lock.
func (p *taskPlan) lines() []string {
	out := make([]string, 0, len(p.Tasks))
	for _, t := range p.Tasks {
		line := fmt.Sprintf("%d %s: %s", t.ID, t.Status, t.Label)
		if len(t.After) > 0 && t.Status == taskWaiting {
			line += fmt.Sprintf(" (after %v)", t.After)
		}
		if t.Why != "" && t.Status != taskWorking {
			line += " (" + firstLine(t.Why) + ")"
		}
		out = append(out, line)
	}
	return out
}

// withPlan adds the plan and what to do next to an answer for the model.
func (r *run) withPlan(out map[string]any) map[string]any {
	p := r.s.tasks.Load()
	if !p.running() {
		return out
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	out["plan"] = p.lines()
	counts := map[taskStatus]int{}
	for _, t := range p.Tasks {
		counts[t.Status]++
	}
	switch {
	case p.Paused != "":
		out["paused"], out["next"] = p.Paused, askThePerson
	case counts[taskDecide] > 0:
		out["next"] = "Check the condition of each task that needs a decision against the results, then call decide_plan with start or skip."
	case counts[taskWorking] > 0:
		out["next"] = "Tell the person in a sentence what is done, then call next_result."
	case counts[taskWaiting] > 0:
		out["next"] = "There is too little time or budget left to start the rest. Tell the person what is done and what is left; " +
			"they can say continue to do the rest."
	default:
		out["next"] = "Every task has ended. Write the final answer for the person from the results."
	}
	return out
}

// unfinishedPlan is the note for a model that stopped while its plan still runs, or "" when it may stop.
func (r *run) unfinishedPlan() string {
	if r.team == nil || r.nudges >= maxPlanNudges || !r.s.tasks.Load().open() {
		return ""
	}
	r.nudges++
	return planNoteStart + ": tasks are still working or need your decision. Call next_result, or decide_plan for one that needs a decision."
}

// open reports whether tasks are working or need a decision the agent can make now.
func (p *taskPlan) open() bool {
	if !p.running() {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Paused == "" && slices.ContainsFunc(p.Tasks, func(t *planTask) bool { return t.Status == taskWorking || t.Status == taskDecide })
}

// unfinished reports whether the plan has tasks that may still run.
func (p *taskPlan) unfinished() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.left()
}

// left reports whether a task is waiting, working or needs a decision. The caller holds the lock.
func (p *taskPlan) left() bool {
	return slices.ContainsFunc(p.Tasks, func(t *planTask) bool {
		return t.Status == taskWaiting || t.Status == taskWorking || t.Status == taskDecide
	})
}

// changed saves the plan and shows it to the app.
func (p *taskPlan) changed() {
	p.mu.Lock()
	event := &agentosv1.PlanChanged{RunId: p.lead.id, Paused: p.Paused}
	finished := p.Paused == ""
	for _, t := range p.Tasks {
		after := make([]int32, 0, len(t.After))
		for _, id := range t.After {
			after = append(after, int32(id))
		}
		event.Tasks = append(event.Tasks, &agentosv1.PlanTask{Id: int32(t.ID), Label: t.Label, Task: t.Task, After: after,
			Status: protoStatus[t.Status], Result: t.Result, Why: t.Why})
		finished = finished && (t.Status == taskDone || t.Status == taskSkipped)
	}
	if p.save != nil {
		var saved []byte
		if !finished {
			saved, _ = json.Marshal(p)
		}
		p.save(saved)
	}
	lead := p.lead
	p.mu.Unlock()
	select {
	case lead.events <- &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Plan{Plan: event}}:
	case <-p.ctx.Done():
	case <-lead.clientDone:
	}
}

// recallPlan prepares saving this conversation's plan, and brings back one that was not finished.
func (r *run) recallPlan(ctx context.Context, store *memory.Store) {
	p := &taskPlan{heard: true, lead: r, ctx: ctx}
	p.save = func(plan []byte) {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), saveTimeout)
		defer cancel()
		if err := store.KeepPlan(ctx, r.spec.name, r.labels.Thread, plan); err != nil {
			r.log.Error("the plan could not be saved; it will not survive a restart", "error", err)
		}
	}
	r.s.tasks.Store(p)
	raw, err := store.Plan(ctx, r.spec.name, r.labels.Thread)
	if err == nil && raw != nil {
		err = json.Unmarshal(raw, p)
	}
	if err != nil {
		p.Tasks, p.Paused = nil, ""
		r.log.Error("the conversation's earlier plan could not be read", "error", err)
	}
	if len(p.Tasks) == 0 {
		return
	}
	for _, t := range p.Tasks {
		if t.Status == taskWorking {
			t.Status, t.Why = taskWaiting, "it was stopped before it finished"
		}
		if !r.recallChanges(ctx, t) && t.Status == taskWaiting {
			t.Status, t.Why = taskDecide, "it was stopped in the middle of a change, and it is not known whether that happened"
			p.Paused, p.heard = fmt.Sprintf("%q %s", t.Label, t.Why), false
		}
	}
	lines, paused := strings.Join(p.lines(), "\n"), p.Paused
	if !p.heard {
		raw, _ := json.Marshal(p)
		p.save(raw)
	}
	r.planNote = "An earlier plan of this conversation is not finished:\n" + lines + "\n"
	if paused != "" {
		r.planNote += "It is paused: " + paused + ".\n"
	}
	r.planNote += "When the person answers about it or asks to carry on, call decide_plan (continue does the waiting tasks; done is for " +
		"a task the person did themselves; start, retry and skip are for one task; stop ends it). When they ask for something else, leave the plan and do that."
}

// recallChanges remembers what a task changed before the engine stopped, so it is not done twice; false
// when it is not known whether one of its changes happened.
func (r *run) recallChanges(ctx context.Context, t *planTask) bool {
	if r.actionLog == nil {
		return true
	}
	certain := true
	for _, id := range t.Runs {
		made, err := r.actionLog.List(ctx, actions.Filter{RunID: id, Limit: 200})
		if err != nil {
			r.log.Error("the changes of an earlier task could not be read", "error", err)
			return false
		}
		for _, a := range made {
			key := a.Tool + "/" + a.ArgumentsHash
			switch a.Status {
			case actions.Done:
				r.sensitive.done[key] = true
				r.sensitive.past[key] = pastChange{run: a.RunID, known: true, output: a.Output}
			case actions.Running, actions.Unknown:
				certain = false
				r.sensitive.done[key] = true
				r.sensitive.past[key] = pastChange{run: a.RunID}
			}
		}
	}
	return certain
}

// changedBefore answers a change that another task, or an earlier try, already made, and refuses any
// change while the plan is paused.
func (r *run) changedBefore(c models.ToolCall, t tool, key string) (models.Message, bool) {
	p := r.s.tasks.Load()
	if !p.running() {
		return models.Message{}, false
	}
	if why := p.blocked(); why != "" && (t.sensitive() && t.risk != tools.RiskOnlyReads) {
		r.heldBack = true
		return toolError(c, why+nothingDone), true
	}
	if r.team != nil && t.sensitive() && t.risk != tools.RiskOnlyReads && p.unfinished() {
		return toolError(c, "Your plan still has tasks to do, and its tasks make the changes, in their order. Call next_result; to add something, "+
			"call make_plan with one more task."+nothingDone), true
	}
	if r.team != nil && (t.surelyChanges() || r.planUsed(t.def.Name)) && t.risk != tools.RiskOnlyReads {
		return toolError(c, "Your plan's tasks made the changes, and they are finished, so do not do any of them again. Write the answer for the "+
			"person from their results. If the person asked for something the plan does not have, call make_plan with one more task."+nothingDone), true
	}
	past, seen := r.sensitive.past[key]
	if !seen || past.run == r.id || !t.surelyChanges() {
		return models.Message{}, false
	}
	if past.known {
		return toolOutput(c, "This was already done for this plan, so it was not done again. Its result was: "+past.output), true
	}
	return toolError(c, "An earlier try may already have done exactly this, so it was not done again. Check what is there, and tell the person."), true
}

// planUsed reports whether one of the plan's crew agents already used this tool to change something.
func (r *run) planUsed(name string) bool {
	for key, past := range r.sensitive.past {
		if past.run != r.id && strings.HasPrefix(key, name+"/") {
			return true
		}
	}
	return false
}

// surelyChanges reports whether a call certainly changes something, unlike a command or a service's unmarked
// tool, which may only read and must see what is true now.
func (t tool) surelyChanges() bool {
	if t.server != "" {
		return t.risk == tools.RiskChanges || t.risk == tools.RiskDeletes
	}
	return t.run == nil && len(t.effects) > 0
}
