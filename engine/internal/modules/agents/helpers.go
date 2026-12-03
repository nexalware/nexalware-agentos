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

	agentosv1 "github.com/nexalware/agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/agentos/engine/internal/modules/models"
)

// The built-in tools an agent uses to lead helpers.
const (
	startHelper  = "start_helper"
	nextResult   = "next_result"
	listHelpers  = "list_helpers"
	cancelHelper = "cancel_helper"
)

// Bounds of a team of helpers.
const (
	maxHelpersPerRun = 32
	defaultWait      = 60 * time.Second
	maxWait          = 300 * time.Second
	maxLabel         = 60
)

// leadNote is added to the instructions of an agent that may start helpers.
const leadNote = "You can split big tasks among helpers that work at the same time. Do simple requests yourself. " +
	"Use start_helper for parts that are independent, need different tools, or are too big to do in one go. " +
	"Each helper sees only the task you give it, so write each task in full. Start every independent part at once, " +
	"then call next_result to collect the answers one at a time. After each answer, tell the user in one or two short " +
	"sentences what that helper found and which parts you are still waiting for. When every helper is back, give the " +
	"final answer, complete on its own. If a helper could not finish, say in plain words which part is missing."

// helperNote opens the instructions of every helper.
const helperNote = "You are a helper. Do only the task you are given and answer with what you found, briefly and completely. " +
	"Nobody else sees your work except the agent that started you."

var helperDefs, helperSchemas = helperTools()

// helperTools describes the built-in helper tools and compiles their argument schemas.
func helperTools() ([]models.ToolDef, map[string]tool) {
	specs := []struct{ name, description, schema string }{
		{startHelper, "Starts a helper on one part of the task and returns its id at once. The helper sees only this task.",
			`{"type":"object","properties":{` +
				`"task":{"type":"string","minLength":1,"description":"The whole part, with every detail the helper needs."},` +
				`"label":{"type":"string","maxLength":60,"description":"A few words naming this part for the user, e.g. Nigeria."},` +
				`"tools":{"type":"array","items":{"type":"string"},"maxItems":64,"description":"Names of your tools the helper may use; all of them when left out."},` +
				`"tier":{"type":"string","enum":["frontier","standard","small"],"description":"A cheaper model for simple parts; your own model when left out."}},` +
				`"required":["task"],"additionalProperties":false}`},
		{nextResult, "Waits for the next helper to finish and returns its answer. Call it again for the next one.",
			`{"type":"object","properties":{"wait_seconds":{"type":"number","minimum":1,"maximum":300,"description":"How long to wait; 60 when left out."}},"additionalProperties":false}`},
		{listHelpers, "Lists your helpers and how each is doing: queued, running, done, failed or cancelled.",
			`{"type":"object","properties":{},"additionalProperties":false}`},
		{cancelHelper, "Stops a helper whose part is no longer needed.",
			`{"type":"object","properties":{"id":{"type":"string","minLength":1}},"required":["id"],"additionalProperties":false}`},
	}
	defs := make([]models.ToolDef, 0, len(specs))
	parsed := map[string]tool{}
	for _, s := range specs {
		schema, raw, err := compileSchema(s.schema)
		if err != nil {
			panic(fmt.Sprintf("helper tool %s: %v", s.name, err))
		}
		def := models.ToolDef{Name: s.name, Description: s.description, Parameters: raw}
		defs = append(defs, def)
		parsed[s.name] = tool{def: def, schema: schema}
	}
	return defs, parsed
}

// reserved reports whether a tool name belongs to the built-in helper tools.
func reserved(name string) bool {
	_, ok := helperSchemas[name]
	return ok
}

// helperStatus is where a helper stands.
type helperStatus string

// Helper statuses, as the agent's model reads them.
const (
	queued    helperStatus = "queued"
	running   helperStatus = "running"
	done      helperStatus = "done"
	failed    helperStatus = "failed"
	cancelled helperStatus = "cancelled"
)

// helper is one helper of a run.
//
// Fields:
//
//	collected: The agent has read its answer with next_result.
//	stopped: The agent or the end of the run cancelled it.
type helper struct {
	id        string
	label     string
	run       *run
	cancel    context.CancelFunc
	status    helperStatus
	answer    string
	why       string
	started   time.Time
	seconds   float64
	collected bool
	stopped   bool
}

// team is the helpers of one run; only the run's own agent leads one.
//
// Fields:
//
//	size: Helpers that may work at once.
//	slots: Holds a token for each helper working now.
//	finished: Helpers whose answers the agent has not read yet, in the order they ended.
//	poke: Wakes next_result when the user sends a message.
type team struct {
	size     int
	slots    chan struct{}
	poke     chan struct{}
	wg       sync.WaitGroup
	mu       sync.Mutex
	helpers  []*helper
	finished []*helper
	arrived  chan struct{}
}

// newTeam returns an empty team of at most size helpers at once.
func newTeam(size int) *team {
	return &team{size: size, slots: make(chan struct{}, size), poke: make(chan struct{}, 1), arrived: make(chan struct{}, 1)}
}

// formTeam lets the run's agent lead helpers when the developer, the owner and its model allow it;
// limit is the owner's cap, or -1 for none.
func (r *run) formTeam(limit int) {
	size := r.spec.helpers
	if limit >= 0 {
		size = min(size, limit)
	}
	if size > 0 && leads(r.spec.model, r.service.Router()) {
		r.team = newTeam(size)
	}
}

// toolDefs returns the tools offered to the model: the agent's own, then the helper tools when it leads.
func (r *run) toolDefs() []models.ToolDef {
	if r.team == nil {
		return r.spec.defs
	}
	return append(slices.Clip(r.spec.defs), helperDefs...)
}

// instructions returns the system instructions: the developer's, then how to lead helpers.
func (r *run) instructions() string {
	if r.team == nil {
		return r.spec.instructions
	}
	if strings.TrimSpace(r.spec.instructions) == "" {
		return leadNote
	}
	return r.spec.instructions + "\n\n" + leadNote
}

// helperTool runs one call of a built-in helper tool.
func (r *run) helperTool(ctx context.Context, c models.ToolCall, arguments string) models.Message {
	var out any
	var err error
	switch c.Name {
	case startHelper:
		out, err = r.startHelper(ctx, arguments)
	case nextResult:
		out, err = r.nextResult(ctx, arguments)
	case listHelpers:
		out = r.team.list()
	case cancelHelper:
		out, err = r.cancelHelper(ctx, arguments)
	}
	if err != nil {
		return toolError(c, err.Error())
	}
	text, _ := json.Marshal(out)
	return toolOutput(c, string(text))
}

// startHelper starts a helper on one part; it never gives the helper more than the agent has.
func (r *run) startHelper(ctx context.Context, arguments string) (any, error) {
	var in struct {
		Task  string   `json:"task"`
		Label string   `json:"label"`
		Tools []string `json:"tools"`
		Tier  string   `json:"tier"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return nil, errors.New("the arguments could not be read")
	}
	if why := r.cannotStart(); why != "" {
		return nil, errors.New(why)
	}
	sp, err := r.helperSpec(in.Tools, in.Tier)
	if err != nil {
		return nil, err
	}
	label := strings.TrimSpace(in.Label)
	if label == "" {
		label = in.Task
	}
	label = clean(strings.Join(strings.Fields(label), " "), maxLabel)
	t := r.team
	t.mu.Lock()
	if len(t.helpers) >= maxHelpersPerRun {
		t.mu.Unlock()
		return nil, fmt.Errorf("this run already started %d helpers, the most allowed; finish with what you have", maxHelpersPerRun)
	}
	hctx, cancel := context.WithCancel(ctx)
	h := &helper{id: fmt.Sprintf("h%d", len(t.helpers)+1), label: label, run: r.helperRun(sp), cancel: cancel, status: queued}
	t.helpers = append(t.helpers, h)
	t.wg.Add(1)
	t.mu.Unlock()
	r.helperProgress(ctx, h, agentosv1.ProgressKind_PROGRESS_KIND_HELPER_STARTED, "Started a helper: "+label)
	h.run.log.Info("helper started", "helper", h.id, "model", sp.model, "tools", len(sp.tools))
	go r.work(hctx, h, in.Task)
	return map[string]string{"id": h.id, "label": label, "status": string(queued)}, nil
}

// cannotStart says why no helper can start now, or "" when one can: the model now answering must
// lead helpers, and enough time and budget must be left to combine the answers.
func (r *run) cannotStart() string {
	r.mu.Lock()
	model := r.model
	r.mu.Unlock()
	if model != "" && !leads(model, r.service.Router()) {
		return "helpers are not available with the model answering now; do the rest of the work yourself"
	}
	if r.clock.left() < r.spec.timeout*30/100 {
		return "too little time is left to start a helper; finish with what you have"
	}
	if r.s.maxCost > 0 && r.s.maxCost-r.s.spent() < r.s.maxCost*30/100 {
		return "too little of the budget is left to start a helper; finish with what you have"
	}
	return ""
}

// helperSpec builds a helper's agent: the chosen subset of the agent's tools, the agent's model or a
// cheaper tier, and no helpers of its own.
func (r *run) helperSpec(names []string, tier string) (spec, error) {
	sp := r.spec
	sp.helpers = 0
	sp.memory = false
	sp.maxCost = 0
	sp.instructions = helperNote
	if strings.TrimSpace(r.spec.instructions) != "" {
		sp.instructions += "\n\nThe agent you help works under these instructions; follow them where they apply:\n" + r.spec.instructions
	}
	if names != nil {
		sp.tools, sp.defs = map[string]tool{}, nil
		for _, name := range names {
			t, ok := r.spec.tools[name]
			if !ok {
				return spec{}, fmt.Errorf("you have no tool named %q to give a helper", name)
			}
			if _, dup := sp.tools[name]; dup {
				continue
			}
			sp.tools[name] = t
			sp.defs = append(sp.defs, t.def)
		}
	}
	if tier != "" {
		model, err := r.helperModel(models.Tier(tier))
		if err != nil {
			return spec{}, err
		}
		sp.model = model
	}
	return sp, nil
}

// helperModel returns the tier a helper asked for, when it is the agent's own tier or cheaper.
func (r *run) helperModel(tier models.Tier) (string, error) {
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
		return "", errors.New("a helper can use your own model or a cheaper tier only; leave tier out to use your own model")
	}
	return models.AliasProvider + "/" + string(tier), nil
}

// helperRun prepares a helper's run: it starts fresh with only its task and shares the agent's
// stream, clock, budget, approver and memory of sensitive actions, so limits hold across helpers.
func (r *run) helperRun(sp spec) *run {
	h := r.child(sp)
	h.sensitive = r.sensitive
	h.log = r.s.base.With("run", h.id, "agent", sp.name, "parent_run", r.id, "helper", true)
	return h
}

// work runs one helper once a slot is free and records how it ended.
func (r *run) work(ctx context.Context, h *helper, task string) {
	t := r.team
	defer t.wg.Done()
	select {
	case t.slots <- struct{}{}:
	case <-ctx.Done():
		r.end(h, cancelled, "", "it was stopped before it started", "")
		return
	}
	defer func() { <-t.slots }()
	t.mu.Lock()
	if h.stopped {
		t.mu.Unlock()
		r.end(h, cancelled, "", "it was stopped before it started", "")
		return
	}
	h.status, h.started = running, time.Now()
	t.mu.Unlock()
	result, err := h.run.execute(ctx, models.Message{Role: models.RoleUser, Parts: []models.Part{{Text: task}}})
	switch {
	case err == nil:
		r.end(h, done, result.GetText(), "", "")
	case ctx.Err() != nil && r.stoppedHelper(h):
		r.end(h, cancelled, "", "it was stopped", "")
	default:
		r.end(h, failed, "", err.Error(), reasonOf(ctx, err))
	}
}

// stoppedHelper reports whether the agent or the end of the run cancelled a helper.
func (r *run) stoppedHelper(h *helper) bool {
	r.team.mu.Lock()
	defer r.team.mu.Unlock()
	return h.stopped
}

// end records how a helper ended, logs it with code as the reason it failed, tells the user in plain
// words, and hands its answer to next_result.
func (r *run) end(h *helper, status helperStatus, answer, why, code string) {
	t := r.team
	t.mu.Lock()
	h.status, h.answer, h.why = status, answer, why
	if !h.started.IsZero() {
		h.seconds = time.Since(h.started).Seconds()
	}
	if status != cancelled {
		t.finished = append(t.finished, h)
	}
	t.mu.Unlock()
	select {
	case t.arrived <- struct{}{}:
	default:
	}
	r.adopt(h.run.ended(kindHelper, string(status), code, false))
	ctx := context.Background()
	switch status {
	case done:
		r.helperProgress(ctx, h, agentosv1.ProgressKind_PROGRESS_KIND_HELPER_FINISHED, "Finished: "+h.label)
	case failed:
		r.helperProgress(ctx, h, agentosv1.ProgressKind_PROGRESS_KIND_HELPER_FAILED, "Couldn't finish: "+h.label)
	case cancelled:
		r.helperProgress(ctx, h, agentosv1.ProgressKind_PROGRESS_KIND_HELPER_CANCELLED, "Stopped: "+h.label)
	}
}

// helperProgress tells the user what a helper is doing; it never blocks once the run has ended.
func (r *run) helperProgress(ctx context.Context, h *helper, kind agentosv1.ProgressKind, message string) {
	event := &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Progress{Progress: &agentosv1.Progress{
		Kind: kind, RunId: h.run.id, ParentRunId: r.id, Task: h.label, Message: message,
	}}}
	select {
	case r.events <- event:
	case <-ctx.Done():
	case <-r.clientDone:
	}
}

// nextResult returns the next answer that came back, waiting for one while helpers work.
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
			return answerOf(h), nil
		}
		working := t.working()
		t.mu.Unlock()
		if len(working) == 0 {
			return nil, errors.New("no helper is working and every answer has been collected")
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

// answerOf is what next_result reports for a helper that ended.
func answerOf(h *helper) map[string]string {
	out := map[string]string{"id": h.id, "label": h.label, "status": string(h.status)}
	if h.status == done {
		out["answer"] = h.answer
	} else {
		out["error"] = "the helper could not finish: " + h.why
	}
	return out
}

// working names the helpers still queued or running; the caller holds the lock.
func (t *team) working() []string {
	var names []string
	for _, h := range t.helpers {
		if h.status == queued || h.status == running {
			names = append(names, h.id+" ("+h.label+")")
		}
	}
	return names
}

// list reports every helper and how it is doing.
func (t *team) list() []map[string]string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]map[string]string, 0, len(t.helpers))
	for _, h := range t.helpers {
		out = append(out, map[string]string{"id": h.id, "label": h.label, "status": string(h.status)})
	}
	return out
}

// cancelHelper stops one helper that is still queued or running.
func (r *run) cancelHelper(_ context.Context, arguments string) (any, error) {
	var in struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return nil, errors.New("the arguments could not be read")
	}
	t := r.team
	t.mu.Lock()
	defer t.mu.Unlock()
	for _, h := range t.helpers {
		if h.id != in.ID {
			continue
		}
		if h.status != queued && h.status != running {
			return nil, fmt.Errorf("helper %s already ended: %s", h.id, h.status)
		}
		h.stopped = true
		h.cancel()
		return map[string]string{"id": h.id, "status": "cancelling"}, nil
	}
	return nil, fmt.Errorf("there is no helper with the id %q", in.ID)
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

// endTeam stops every helper still working, waits for all of them, and returns their summaries;
// nothing a helper started is left running after its agent ends.
func (r *run) endTeam() []*agentosv1.HelperSummary {
	t := r.team
	if t == nil {
		return nil
	}
	t.mu.Lock()
	for _, h := range t.helpers {
		if h.status == queued || h.status == running {
			h.stopped = true
			h.cancel()
		}
	}
	t.mu.Unlock()
	t.wg.Wait()
	summaries := make([]*agentosv1.HelperSummary, 0, len(t.helpers))
	for _, h := range t.helpers {
		h.cancel()
		summaries = append(summaries, &agentosv1.HelperSummary{
			RunId: h.run.id, Task: h.label, Outcome: outcomeOf(h.status), Model: h.run.model,
			Seconds: h.seconds, Usage: models.ProtoUsage(h.run.usage), CostUsd: h.run.cost, CostKnown: h.run.costKnown,
		})
	}
	return summaries
}

// outcomeOf maps a helper's status to the protocol's outcome.
func outcomeOf(s helperStatus) agentosv1.HelperOutcome {
	switch s {
	case done:
		return agentosv1.HelperOutcome_HELPER_OUTCOME_COMPLETED
	case failed:
		return agentosv1.HelperOutcome_HELPER_OUTCOME_FAILED
	}
	return agentosv1.HelperOutcome_HELPER_OUTCOME_CANCELLED
}
