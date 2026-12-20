package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

// The built-in tools an agent uses to lead crew agents.
const (
	startCrewAgent  = "start_crew_agent"
	nextResult      = "next_result"
	listCrewAgents  = "list_crew_agents"
	cancelCrewAgent = "cancel_crew_agent"
	makePlan        = "make_plan"
	decidePlan      = "decide_plan"
)

// Bounds of a team of crew agents.
const (
	maxCrewAgentsPerRun = 48
	defaultWait         = 60 * time.Second
	maxWait             = 300 * time.Second
	maxLabel            = 60
)

// leadNote is added to the instructions of an agent that may start crew agents.
const leadNote = "You lead a crew that works at the same time. Do a request with one small task yourself. When a request has " +
	"several tasks, or must be done in an order, call make_plan first: the engine keeps the order, starts each task and " +
	"tells you the results through next_result. For one big task, such as building a project, writing several files or researching several " +
	"things, first tell the user your plan in a few short lines, then use start_crew_agent for the parts that can be " +
	"done on their own, and do the part that joins them up yourself. Each crew agent sees only the task you give it, " +
	"so write each task in full: what to make, where, and how it fits with the rest. When crew agents change files, give " +
	"each its own files and never the same file to two of them. Start every independent part at once, then call " +
	"next_result to collect the answers one at a time. Keep the user informed as you go: after each part is done, by " +
	"you or a crew agent, say in one or two short sentences what is done and what is next. Keep working until the task " +
	"is finished; stop to ask the user only when you need a decision only they can make, or you find something risky " +
	"or surprising. When you made something, check it works, for example by running its tests. Then give the final " +
	"answer, complete on its own. If a part could not be finished, say in plain words which part is missing."

// crewAgentNote opens the instructions of every crew agent.
const crewAgentNote = "You are a crew agent. Do only the task you are given and answer with what you found, briefly and completely. " +
	"Nobody else sees your work except the agent that started you."

var crewAgentDefs, crewAgentSchemas = crewAgentTools()

// crewAgentTools describes the built-in crew agent tools and compiles their argument schemas.
func crewAgentTools() ([]models.ToolDef, map[string]tool) {
	specs := []struct{ name, description, schema string }{
		{startCrewAgent, "Starts a crew agent on one part of the task and returns its id at once. The crew agent sees only this task.",
			`{"type":"object","properties":{` +
				`"task":{"type":"string","minLength":1,"description":"The whole part, with every detail the crew agent needs."},` +
				`"label":{"type":"string","maxLength":60,"description":"A few words naming this part for the user, e.g. Nigeria."},` +
				`"tools":{"type":"array","items":{"type":"string"},"maxItems":64,"description":"Names of your tools the crew agent may use; all of them when left out."},` +
				`"tier":{"type":"string","enum":["frontier","standard","small"],"description":"A cheaper model for simple parts; your own model when left out."}},` +
				`"required":["task"],"additionalProperties":false}`},
		{nextResult, "Waits for the next crew agent to finish and returns its answer. Call it again for the next one.",
			`{"type":"object","properties":{"wait_seconds":{"type":"number","minimum":1,"maximum":300,"description":"How long to wait; 60 when left out."}},"additionalProperties":false}`},
		{listCrewAgents, "Lists your crew agents and how each is doing: queued, running, done, failed or cancelled.",
			`{"type":"object","properties":{},"additionalProperties":false}`},
		{makePlan, "Use this first when the request has more than one task. Saves the plan and starts every task that waits for nothing, " +
			"each done by a crew agent, so never do a plan's task yourself; then call next_result until every task is finished. Call it again to change tasks that have not started.",
			`{"type":"object","properties":{"tasks":{"type":"array","minItems":1,"maxItems":20,"items":{"type":"object","properties":{` +
				`"id":{"type":"integer","minimum":1},` +
				`"label":{"type":"string","maxLength":60,"description":"The task in a few words for the person, e.g. Fix the website."},` +
				`"task":{"type":"string","minLength":1,"description":"The whole task, with every detail the crew agent needs; it sees nothing else."},` +
				`"after":{"type":"array","items":{"type":"integer"},"description":"Ids of the tasks that must be done first. When unsure, wait."},` +
				`"only_if":{"type":"string","maxLength":300,"description":"A condition on earlier results; you decide whether it holds before the task starts."}},` +
				`"required":["id","label","task"],"additionalProperties":false}}},"required":["tasks"],"additionalProperties":false}`},
		{decidePlan, "Decides about a plan: start, retry or skip one task, or continue or stop the whole plan. Use done when the person says they did " +
			"a task themselves, so the tasks after it can start. After a pause, ask the person first; it works only once they answered.",
			`{"type":"object","properties":{"choice":{"type":"string","enum":["start","retry","skip","done","continue","stop"]},` +
				`"task":{"type":"integer","description":"The task's id, for start, retry, skip and done."},` +
				`"note":{"type":"string","maxLength":1000,"description":"What to do differently, e.g. the person's own words."}},` +
				`"required":["choice"],"additionalProperties":false}`},
		{cancelCrewAgent, "Stops a crew agent whose part is no longer needed.",
			`{"type":"object","properties":{"id":{"type":"string","minLength":1}},"required":["id"],"additionalProperties":false}`},
	}
	defs := make([]models.ToolDef, 0, len(specs))
	parsed := map[string]tool{}
	for _, s := range specs {
		schema, raw, err := compileSchema(s.schema)
		if err != nil {
			panic(fmt.Sprintf("crew agent tool %s: %v", s.name, err))
		}
		def := models.ToolDef{Name: s.name, Description: s.description, Parameters: raw}
		defs = append(defs, def)
		parsed[s.name] = tool{def: def, schema: schema}
	}
	return defs, parsed
}

// reserved reports whether a tool name belongs to the built-in crew agent tools.
func reserved(name string) bool {
	_, ok := crewAgentSchemas[name]
	return ok
}

// crewAgentStatus is where a crew agent stands.
type crewAgentStatus string

// Crew agent statuses, as the agent's model reads them.
const (
	queued    crewAgentStatus = "queued"
	running   crewAgentStatus = "running"
	done      crewAgentStatus = "done"
	failed    crewAgentStatus = "failed"
	cancelled crewAgentStatus = "cancelled"
)

// crew agent is one crew agent of a run.
//
// Fields:
//
//	collected: The agent has read its answer with next_result.
//	stopped: The agent or the end of the run cancelled it.
//	task: The plan's task it does; 0 for none.
type crewAgent struct {
	id        string
	label     string
	run       *run
	cancel    context.CancelFunc
	status    crewAgentStatus
	answer    string
	why       string
	started   time.Time
	seconds   float64
	collected bool
	stopped   bool
	task      int
}

// team is the crew agents of one run; only the run's own agent leads one.
//
// Fields:
//
//	size: Crew agents that may work at once.
//	slots: Holds a token for each crew agent working now.
//	finished: Crew agents whose answers the agent has not read yet, in the order they ended.
//	poke: Wakes next_result when the user sends a message.
//	closed: The run is ending, so nothing new starts.
//	narrowed, owed: Slots given up because the AI service is busy, and how many of those are still in use.
type team struct {
	size       int
	slots      chan struct{}
	poke       chan struct{}
	wg         sync.WaitGroup
	mu         sync.Mutex
	crewAgents []*crewAgent
	finished   []*crewAgent
	arrived    chan struct{}
	closed     bool
	narrowed   int
	owed       int
}

// newTeam returns an empty team of at most size crew agents at once.
func newTeam(size int) *team {
	return &team{size: size, slots: make(chan struct{}, size), poke: make(chan struct{}, 1), arrived: make(chan struct{}, 1)}
}

// formTeam lets the run's agent lead crew agents when the developer, the owner and its model allow it;
// limit is the owner's cap, or -1 for none.
func (r *run) formTeam(limit int) {
	size := r.spec.crewAgents
	if limit >= 0 {
		size = min(size, limit)
	}
	if size > 0 && leads(r.spec.model, r.service.Router()) {
		r.team = newTeam(size)
	}
}

// toolDefs returns the tools offered to the model, loaded tools last.
func (r *run) toolDefs() []models.ToolDef {
	defs := r.askWhy(r.sentDefs())
	if len(r.stash) > 0 {
		defs = append(slices.Clip(defs), readMoreDef)
	}
	if r.readsOld(readOldName) {
		defs = append(slices.Clip(defs), readOldDef)
	}
	return defs
}

// sentDefs returns the tools sent before any engine tool for reading results in parts.
func (r *run) sentDefs() []models.ToolDef {
	if !r.spec.findTools {
		if r.team == nil {
			return r.spec.defs
		}
		return append(slices.Clip(r.spec.defs), crewAgentDefs...)
	}
	defs := make([]models.ToolDef, 0, len(r.spec.defs))
	for _, def := range r.spec.defs {
		if !r.spec.tools[def.Name].heldBack() {
			defs = append(defs, def)
		}
	}
	defs = append(defs, findToolsDef)
	if r.team != nil {
		defs = append(defs, crewAgentDefs...)
	}
	for _, name := range slices.Concat(r.ready, r.loaded) {
		defs = append(defs, r.spec.tools[name].def)
	}
	return defs
}

// instructions returns the system instructions: the developer's, the services note, how to lead.
func (r *run) instructions() string {
	var parts []string
	if strings.TrimSpace(r.spec.instructions) != "" {
		parts = append(parts, r.spec.instructions)
	}
	if note := r.servicesNote(); note != "" {
		parts = append(parts, note)
	}
	if r.team != nil {
		parts = append(parts, leadNote)
	}
	if r.team != nil && r.planNote != "" {
		parts = append(parts, r.planNote)
	}
	return strings.Join(parts, "\n\n")
}

// crewAgentTool runs one call of a built-in crew agent tool.
func (r *run) crewAgentTool(ctx context.Context, c models.ToolCall, arguments string) models.Message {
	var out any
	var err error
	switch c.Name {
	case startCrewAgent:
		out, err = r.startCrewAgent(ctx, arguments)
	case nextResult:
		out, err = r.nextResult(ctx, arguments)
	case listCrewAgents:
		out = r.team.list()
	case cancelCrewAgent:
		out, err = r.cancelCrewAgent(ctx, arguments)
	case makePlan:
		out, err = r.makePlan(ctx, arguments)
	case decidePlan:
		out, err = r.decidePlan(ctx, arguments)
	}
	if err != nil {
		return toolError(c, err.Error())
	}
	text, _ := json.Marshal(out)
	return toolOutput(c, string(text))
}

// startCrewAgent starts a crew agent on one part; it never gives the crew agent more than the agent has.
func (r *run) startCrewAgent(ctx context.Context, arguments string) (any, error) {
	var in struct {
		Task  string   `json:"task"`
		Label string   `json:"label"`
		Tools []string `json:"tools"`
		Tier  string   `json:"tier"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return nil, errors.New("the arguments could not be read")
	}
	if why := r.s.tasks.Load().blocked(); why != "" {
		return nil, errors.New(why)
	}
	if why := r.cannotStart(); why != "" {
		return nil, errors.New(why)
	}
	sp, err := r.crewAgentSpec(in.Tools, in.Tier)
	if err != nil {
		return nil, err
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		label = in.Task
	}
	h, err := r.hire(ctx, sp, clean(strings.Join(strings.Fields(label), " "), maxLabel), in.Task, 0)
	if err != nil {
		return nil, err
	}
	r.takeLead()
	return map[string]string{"id": h.id, "label": h.label, "status": string(queued)}, nil
}

// hire starts one crew agent on a task; number is its place in the plan, or 0.
func (r *run) hire(ctx context.Context, sp spec, label, task string, number int) (*crewAgent, error) {
	t := r.team
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil, errors.New("the run is ending, so nothing new starts")
	}
	if len(t.crewAgents) >= maxCrewAgentsPerRun {
		t.mu.Unlock()
		return nil, fmt.Errorf("this run already started %d crew agents, the most allowed; finish with what you have", maxCrewAgentsPerRun)
	}
	hctx, cancel := context.WithCancel(ctx)
	h := &crewAgent{id: fmt.Sprintf("h%d", len(t.crewAgents)+1), label: label, run: r.crewAgentRun(sp), cancel: cancel, status: queued, task: number}
	h.run.label = label
	t.crewAgents = append(t.crewAgents, h)
	t.wg.Add(1)
	t.mu.Unlock()
	r.crewAgentProgress(ctx, h, agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_STARTED, "Started a crew agent: "+label)
	h.run.log.Info("crew agent started", "crew_agent", h.id, "model", sp.model, "tools", len(sp.tools))
	go r.work(hctx, h, task)
	return h, nil
}

// cannotStart says why no crew agent can start now, or "" when one can: the model now answering must
// lead crew agents, and enough time and budget must be left to combine the answers.
func (r *run) cannotStart() string {
	r.mu.Lock()
	model := r.model
	r.mu.Unlock()
	if model != "" && !leads(model, r.service.Router()) {
		return "crew agents are not available with the model answering now; do the rest of the work yourself"
	}
	return r.tooLate()
}

// tooLate says why too little time or budget is left to start a crew agent, or "".
func (r *run) tooLate() string {
	if r.clock.left() < r.spec.timeout*30/100 {
		return "too little time is left to start a crew agent; finish with what you have"
	}
	if r.s.maxCost > 0 && r.s.maxCost-r.s.spent() < r.s.maxCost*30/100 {
		return "too little of the budget is left to start a crew agent; finish with what you have"
	}
	return ""
}

// crewAgentSpec builds a crew agent's agent: the chosen subset of the agent's tools, the agent's model or a
// cheaper tier, and no crew agents of its own.
func (r *run) crewAgentSpec(names []string, tier string) (spec, error) {
	sp := r.spec
	sp.crewAgents = 0
	sp.memory = false
	sp.maxCost = 0
	sp.instructions = crewAgentNote
	if strings.TrimSpace(r.spec.instructions) != "" {
		sp.instructions += "\n\nThe agent you help works under these instructions; follow them where they apply:\n" + r.spec.instructions
	}
	if names != nil {
		sp.tools, sp.defs = map[string]tool{}, nil
		for _, name := range names {
			t, ok := r.spec.tools[name]
			if !ok {
				return spec{}, fmt.Errorf("you have no tool named %q to give a crew agent", name)
			}
			if _, dup := sp.tools[name]; dup {
				continue
			}
			t.alwaysShow = true
			sp.tools[name] = t
			sp.defs = append(sp.defs, t.def)
		}
	}
	if tier != "" {
		model, err := r.crewAgentModel(models.Tier(tier))
		if err != nil {
			return spec{}, err
		}
		sp.model = model
	}
	return sp, nil
}

// crewAgentModel returns the tier a crew agent asked for, when it is the agent's own tier or cheaper.
func (r *run) crewAgentModel(tier models.Tier) (string, error) {
	own := 0
	prefix, rest, _ := strings.Cut(r.spec.model, "/")
	switch {
	case r.spec.model == models.AgentAlias:
		own = models.TierStandard.Rank()
	case prefix == models.AliasProvider:
		own = models.Tier(rest).Rank()
	default:
		if m, ok := r.service.Router().Catalog().Lookup(r.spec.model); ok {
			own = m.Tier.Rank()
		}
	}
	if tier.Rank() == 0 || tier.Rank() > own {
		return "", errors.New("a crew agent can use your own model or a cheaper tier only; leave tier out to use your own model")
	}
	return models.AliasProvider + "/" + string(tier), nil
}

// crewAgentRun prepares a crew agent's run: it starts fresh with only its task and shares the agent's
// stream, clock, budget, approver and memory of sensitive actions, so limits hold across crew agents.
func (r *run) crewAgentRun(sp spec) *run {
	h := r.child(sp)
	h.sensitive = r.sensitive
	h.crew = r.team
	h.log = r.s.base.With("run", h.id, "agent", sp.name, "parent_run", r.id, "crew_agent", true)
	return h
}

// work runs one crew agent once a slot is free and records how it ended.
func (r *run) work(ctx context.Context, h *crewAgent, task string) {
	t := r.team
	defer t.wg.Done()
	select {
	case t.slots <- struct{}{}:
	case <-ctx.Done():
		r.end(h, cancelled, "", "it was stopped before it started", "")
		return
	}
	defer t.leaveSlot()
	t.mu.Lock()
	if h.stopped {
		t.mu.Unlock()
		r.end(h, cancelled, "", "it was stopped before it started", "")
		return
	}
	h.status, h.started = running, time.Now()
	t.mu.Unlock()
	whole := ctx
	if h.task > 0 {
		h.run.clock = r.clock.child(r.spec.timeout * 60 / 100)
		timed, stop := context.WithCancelCause(ctx)
		defer stop(nil)
		go h.run.clock.watch(timed, stop)
		ctx = timed
	}
	result, err := h.run.execute(ctx, models.Message{Role: models.RoleUser, Parts: []models.Part{{Text: task}}})
	switch {
	case err == nil:
		r.end(h, done, result.GetText(), "", "")
	case whole.Err() == nil && h.task > 0 && (errors.Is(context.Cause(ctx), errTimedOut) || errors.Is(err, errTimedOut)):
		r.end(h, failed, "", "it took too long and was stopped", string(models.CodeTimeout))
	case ctx.Err() != nil && r.stoppedCrewAgent(h):
		r.end(h, cancelled, "", "it was stopped", "")
	default:
		r.end(h, failed, "", err.Error(), reasonOf(ctx, err))
	}
}

// stoppedCrewAgent reports whether the agent or the end of the run cancelled a crew agent.
func (r *run) stoppedCrewAgent(h *crewAgent) bool {
	r.team.mu.Lock()
	defer r.team.mu.Unlock()
	return h.stopped
}

// end records how a crew agent ended, logs it with code as the reason it failed, tells the user in plain
// words, and hands its answer to next_result.
func (r *run) end(h *crewAgent, status crewAgentStatus, answer, why, code string) {
	t := r.team
	again := r.taskEnded(h, &status, &answer, &why, code)
	t.mu.Lock()
	h.status, h.answer, h.why = status, answer, why
	if !h.started.IsZero() {
		h.seconds = time.Since(h.started).Seconds()
	}
	if status != cancelled && !again {
		t.finished = append(t.finished, h)
	}
	t.mu.Unlock()
	select {
	case t.arrived <- struct{}{}:
	default:
	}
	r.adopt(h.run.ended(kindCrewAgent, string(status), code, false))
	if again {
		return
	}
	ctx := context.Background()
	switch status {
	case done:
		r.crewAgentProgress(ctx, h, agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_FINISHED, "Finished: "+h.label)
	case failed:
		r.crewAgentProgress(ctx, h, agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_FAILED, "Couldn't finish: "+h.label)
	case cancelled:
		r.crewAgentProgress(ctx, h, agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_CANCELLED, "Stopped: "+h.label)
	}
}

// crewAgentProgress tells the user what a crew agent is doing; it never blocks once the run has ended.
func (r *run) crewAgentProgress(ctx context.Context, h *crewAgent, kind agentosv1.ProgressKind, message string) {
	event := &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Progress{Progress: &agentosv1.Progress{
		Kind: kind, RunId: h.run.id, ParentRunId: r.id, Task: h.label, Message: message,
	}}}
	select {
	case r.events <- event:
	case <-ctx.Done():
	case <-r.clientDone:
	}
}

// nextResult returns the next answer that came back, waiting for one while crew agents work.
func (r *run) nextResult(ctx context.Context, arguments string) (any, error) {
	var in struct {
		WaitSeconds float64 `json:"wait_seconds"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return nil, errors.New("the arguments could not be read")
	}
	wait := defaultWait
	if in.WaitSeconds > 0 {
		wait = min(time.Duration(in.WaitSeconds*float64(time.Second)), maxWait)
	}
	wait = min(wait, r.clock.left()-r.spec.timeout*15/100)
	t := r.team
	timer := time.NewTimer(max(wait, 0))
	defer timer.Stop()
	for {
		t.mu.Lock()
		if len(t.finished) > 0 {
			h := t.finished[0]
			t.finished = t.finished[1:]
			h.collected = true
			t.mu.Unlock()
			return r.withPlan(answerOf(h)), nil
		}
		working := t.working()
		t.mu.Unlock()
		if len(working) == 0 && r.s.tasks.Load().running() {
			return r.withPlan(map[string]any{}), nil
		}
		if len(working) == 0 {
			return nil, errors.New("no crew agent is working and every answer has been collected")
		}
		select {
		case <-t.arrived:
			continue
		case <-t.poke:
			return map[string]any{"status": "still_waiting", "note": "The user sent a message; read it, then call next_result again.", "working": working}, nil
		case <-timer.C:
			return map[string]any{"status": "still_waiting", "working": working}, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// answerOf is what next_result reports for a crew agent that ended.
func answerOf(h *crewAgent) map[string]any {
	out := map[string]any{"id": h.id, "label": h.label, "status": string(h.status)}
	if h.status == done {
		out["answer"] = h.answer
	} else {
		out["error"] = "the crew agent could not finish: " + h.why
	}
	return out
}

// leaveSlot lets the next crew agent work, unless the AI service is busy and fewer should work at once.
func (t *team) leaveSlot() {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.owed > 0 {
		t.owed--
		return
	}
	<-t.slots
}

// narrow lets one crew agent fewer work at once for the rest of the run, never fewer than one.
func (t *team) narrow() bool {
	if t == nil {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.size-t.narrowed <= 1 {
		return false
	}
	t.narrowed++
	t.owed++
	return true
}

// working names the crew agents still queued or running; the caller holds the lock.
func (t *team) working() []string {
	var names []string
	for _, h := range t.crewAgents {
		if h.status == queued || h.status == running {
			names = append(names, h.id+" ("+h.label+")")
		}
	}
	return names
}

// list reports every crew agent and how it is doing.
func (t *team) list() []map[string]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]map[string]string, 0, len(t.crewAgents))
	for _, h := range t.crewAgents {
		out = append(out, map[string]string{"id": h.id, "label": h.label, "status": string(h.status)})
	}
	return out
}

// cancelCrewAgent stops one crew agent that is still queued or running.
func (r *run) cancelCrewAgent(_ context.Context, arguments string) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return nil, errors.New("the arguments could not be read")
	}
	t := r.team
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, h := range t.crewAgents {
		if h.id != in.ID {
			continue
		}
		if h.status != queued && h.status != running {
			return nil, fmt.Errorf("crew agent %s already ended: %s", h.id, h.status)
		}
		h.stopped = true
		h.cancel()
		return map[string]string{"id": h.id, "status": "cancelling"}, nil
	}
	return nil, fmt.Errorf("there is no crew agent with the id %q", in.ID)
}

// nudge wakes a next_result that is waiting, so the agent can read the user's new message.
func (r *run) nudge() {
	if r.team == nil {
		return
	}
	select {
	case r.team.poke <- struct{}{}:
	default:
	}
}

// endTeam stops every crew agent still working, waits for all of them, and returns their summaries;
// nothing a crew agent started is left running after its agent ends.
func (r *run) endTeam() []*agentosv1.CrewAgentSummary {
	t := r.team
	if t == nil {
		return nil
	}
	t.mu.Lock()
	t.closed = true
	for _, h := range t.crewAgents {
		if h.status == queued || h.status == running {
			h.stopped = true
			h.cancel()
		}
	}
	t.mu.Unlock()
	t.wg.Wait()
	summaries := make([]*agentosv1.CrewAgentSummary, 0, len(t.crewAgents))
	for _, h := range t.crewAgents {
		h.cancel()
		summaries = append(summaries, &agentosv1.CrewAgentSummary{
			RunId: h.run.id, Task: h.label, Outcome: outcomeOf(h.status), Model: h.run.model,
			Seconds: h.seconds, Usage: models.ProtoUsage(h.run.usage), CostUsd: h.run.cost, CostKnown: h.run.costKnown,
		})
	}
	return summaries
}

// outcomeOf maps a crew agent's status to the protocol's outcome.
func outcomeOf(s crewAgentStatus) agentosv1.CrewAgentOutcome {
	switch s {
	case done:
		return agentosv1.CrewAgentOutcome_CREW_AGENT_OUTCOME_COMPLETED
	case failed:
		return agentosv1.CrewAgentOutcome_CREW_AGENT_OUTCOME_FAILED
	}
	return agentosv1.CrewAgentOutcome_CREW_AGENT_OUTCOME_CANCELLED
}
