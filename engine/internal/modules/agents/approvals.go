package agents

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/tidy"
)

// Words the model reads when a sensitive call did not simply succeed.
const (
	nothingDone    = " Nothing was done."
	mayHaveRun     = " It may or may not have happened: check before trying again, and do not repeat it blindly."
	writeTimeout   = 10 * time.Second
	maxSummary     = 1000
	maxLoggedError = 500
	maxText        = 256
)

// sensitiveState is one agent's memory of its sensitive actions in a run, shared with its crew agents so
// repeats and max_total hold across all of them. Waiting approvals live in the run's shared state.
//
// Fields:
//
//	turn: Held for the whole of each sensitive call, so they run one at a time and ask one at a time.
//	done: Tool and argument hash of every action that may have happened, to spot repeats.
//	spent: Amount per tool that counts toward max_total.
//	forRun: Tools approved for the rest of the run, and readingKey for all of a service's reading.
//	past: Changes already made for the plan, so no other task or retry makes them again.
type sensitiveState struct {
	turn   *sync.Mutex
	done   map[string]bool
	spent  map[string]float64
	forRun map[string]string
	past   map[string]pastChange
}

// newSensitive returns an empty memory of sensitive actions.
func newSensitive() sensitiveState {
	return sensitiveState{turn: &sync.Mutex{}, done: map[string]bool{}, spent: map[string]float64{}, forRun: map[string]string{}, past: map[string]pastChange{}}
}

// openLog opens the action log for a run whose agents have sensitive tools; without it they cannot run.
func (m *Module) openLog(ctx context.Context, r *run) (func(), error) {
	if !r.spec.sensitive() {
		return func() {}, nil
	}
	if m.actions == nil {
		return nil, models.Fail(models.CodeActionsDown, "this engine has no action log, so tools with effects or approval cannot run")
	}
	l, release, err := m.actions.Use(ctx)
	if err != nil {
		r.log.Error("action log unavailable", "error", err)
		return nil, models.Fail(models.CodeActionsDown, "the action log cannot be reached, so tools with effects or approval cannot run; try again shortly")
	}
	r.actionLog = l
	return release, nil
}

// decide hands an approver's answer to the approval waiting for it, once; anything else is ignored.
func (r *run) decide(d *agentosv1.ApprovalDecision) {
	r.s.mu.Lock()
	answer, ok := r.s.approvals[d.GetApprovalId()]
	delete(r.s.approvals, d.GetApprovalId())
	r.s.mu.Unlock()
	if !ok {
		r.log.Warn("approval answer ignored: nothing is waiting for it", "action", d.GetApprovalId())
		return
	}
	answer <- d
}

// sensitiveCall runs one call of a sensitive tool: it checks limits, records the action, asks for
// approval when needed, runs it once, and records what happened. missing is what a built-in tool's
// call needs that the person has not allowed for the run yet; reason is the model's, for the person.
func (r *run) sensitiveCall(ctx context.Context, c models.ToolCall, t tool, arguments string, missing []tools.Need, reason string) models.Message {
	r.sensitive.turn.Lock()
	defer r.sensitive.turn.Unlock()
	if len(missing) > 0 && r.s.session != nil {
		missing = r.s.session.Missing(missing)
	}
	sum := sha256.Sum256([]byte(canonical(arguments)))
	hash := hex.EncodeToString(sum[:])
	repeatKey := t.def.Name + "/" + hash
	if m, stop := r.changedBefore(c, t, repeatKey); stop {
		return m
	}
	people := t.people(arguments)
	a := actions.Action{
		ID: newID("act"), RunID: r.id, Agent: r.spec.name, Tool: t.def.Name, Arguments: arguments,
		ArgumentsHash: hash, Effects: t.effects, User: r.labels.User, Thread: r.labels.Thread,
		Repeat: r.sensitive.done[repeatKey] && t.run == nil, CreatedMS: time.Now().UnixMilli(),
	}
	a.IdempotencyKey = idempotencyKey(r.id, a.ID)
	amount, why := t.amountOf(arguments)
	a.Amount = amount
	if why == "" {
		why = r.overLimit(t, amount)
	}
	if why == "" {
		why = r.declinedBefore(t.def.Name, repeatKey)
	}
	approvedBy, preApproved := r.approvedEarlier(t)
	needsAsking := t.approval && !(preApproved && !a.Repeat) || len(missing) > 0 || people >= manyPeople
	if why == "" && needsAsking && !r.reserveApproval() {
		why = fmt.Sprintf("this run already asked for %d approvals, the most allowed", maxApprovalsPerRun)
	}
	switch {
	case why != "":
		a.Status, a.Reason = actions.Refused, why
	case needsAsking:
		a.Status = actions.AwaitingApproval
	default:
		a.Status, a.Approver, a.StartedMS = actions.Running, approvedBy, a.CreatedMS
	}
	if err := r.record(ctx, a); err != nil {
		return toolError(c, "the action log could not be written, so this was not done."+nothingDone)
	}
	if a.Status == actions.Refused {
		return toolError(c, "refused: "+why+"."+nothingDone)
	}
	if a.Status == actions.AwaitingApproval {
		if why = r.approve(ctx, t, a, missing, reason); why != "" {
			return toolError(c, why+nothingDone)
		}
		ctx = tools.Approved(ctx)
	}
	r.sensitive.done[repeatKey] = true
	if amount != nil {
		r.sensitive.spent[t.def.Name] += *amount
	}
	answer, how, reason := r.perform(ctx, c, t, arguments, a.ID, a.IdempotencyKey)
	switch how {
	case answered:
		r.sensitive.past[repeatKey] = pastChange{run: r.id, known: true, output: answer.output}
		r.move(a, actions.Running, actions.Change{Status: actions.Done, Output: answer.output})
		return withPictures(toolOutput(c, tidy.Text(answer.output)), answer.pictures)
	case reportedError:
		r.move(a, actions.Running, actions.Change{Status: actions.Failed, Error: answer.err})
		return toolError(c, answer.err+"."+mayHaveRun)
	}
	r.sensitive.past[repeatKey] = pastChange{run: r.id}
	r.move(a, actions.Running, actions.Change{Status: actions.Unknown, Reason: reason})
	return toolError(c, "no result came back: "+reason+"."+mayHaveRun)
}

// approve asks the approver and waits, with the run's clock stopped; it returns why nothing will be
// done, or "" when the action was approved.
func (r *run) approve(ctx context.Context, t tool, a actions.Action, missing []tools.Need, why string) string {
	answer := make(chan *agentosv1.ApprovalDecision, 1)
	r.s.mu.Lock()
	r.s.approvals[a.ID] = answer
	r.s.mu.Unlock()
	defer func() {
		r.s.mu.Lock()
		delete(r.s.approvals, a.ID)
		r.s.mu.Unlock()
	}()
	request := &agentosv1.ApprovalRequired{
		ApprovalId: a.ID, RunId: r.id, Tool: t.def.Name, ArgumentsJson: a.Arguments,
		TimeoutSeconds: r.spec.approvalTimeout.Seconds(), Summary: summary(t.def.Name, a.Arguments),
		Repeat: a.Repeat, Amount: a.Amount, CanApproveForRun: !t.money() && !a.Repeat && t.people(a.Arguments) < manyPeople && !onlyEveryTime(missing), Agent: r.spec.name,
		Asks: cmp.Or(asks(missing), t.asking), CanApproveAlways: !t.approval && !a.Repeat && r.s.session != nil && tools.CanSave(missing),
		ReadsFrom: t.readsFrom(),
		Why:       why, Action: t.action(a.Arguments, missing), Details: details(a.Arguments), Warning: t.warning(a.Arguments, missing), Task: r.label,
	}
	for _, name := range t.effects {
		request.Effects = append(request.Effects, actions.ToProto(actions.Action{Effects: []string{name}}).GetEffects()...)
	}
	r.clock.pause()
	defer r.clock.resume()
	if err := r.emit(ctx, &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Approval{Approval: request}}); err != nil {
		r.move(a, actions.AwaitingApproval, actions.Change{Status: actions.Expired, Reason: "the run ended before the approver was asked"})
		return "the run ended before the approver could be asked."
	}
	timer := time.NewTimer(r.spec.approvalTimeout)
	defer timer.Stop()
	var d *agentosv1.ApprovalDecision
	select {
	case d = <-answer:
	case <-timer.C:
		r.move(a, actions.AwaitingApproval, actions.Change{Status: actions.Expired, Reason: "no answer in time"})
		r.decline(t.def.Name, a.ArgumentsHash, false)
		return "the approver did not answer in time, so it was rejected. Do not try it again; tell the user."
	case <-r.clientDone:
		r.move(a, actions.AwaitingApproval, actions.Change{Status: actions.Expired, Reason: "the program that asks the approver stopped"})
		return "the program that asks the approver stopped, so it was rejected."
	case <-ctx.Done():
		r.move(a, actions.AwaitingApproval, actions.Change{Status: actions.Expired, Reason: "the run ended before an answer"})
		return "the run ended before the approver answered."
	}
	approver := clean(d.GetApprover(), maxText)
	reason := clean(d.GetReason(), maxText)
	switch {
	case !d.GetApproved():
		r.move(a, actions.AwaitingApproval, actions.Change{Status: actions.Rejected, Approver: approver, Reason: "rejected: " + reason})
		r.decline(t.def.Name, a.ArgumentsHash, d.GetForRun())
		said := "it was declined"
		if d.GetForRun() {
			said = "every " + t.def.Name + " call was declined for the rest of this run"
		}
		if reason != "" {
			said += ": " + reason
		}
		return said + ". Do not try it again or ask a crew agent to; tell the user it was declined."
	case a.Repeat && !d.GetConfirmRepeat():
		r.move(a, actions.AwaitingApproval, actions.Change{Status: actions.Rejected, Approver: approver,
			Reason: "it repeats an earlier action of this run and the approver did not confirm the repeat"})
		return "it repeats an action already done in this run, and the approver did not confirm doing it again."
	}
	always := d.GetAlways() && request.GetCanApproveAlways()
	if always {
		approver += " (always)"
	}
	if !r.move(a, actions.AwaitingApproval, actions.Change{Status: actions.Running, Approver: approver}) {
		return "the approval could not be recorded."
	}
	if always {
		if err := r.s.session.Always(missing); err != nil {
			r.log.Warn("an always answer could not be saved; it holds for this task only", "error", err)
		}
		return ""
	}
	if d.GetAllReading() && request.GetReadsFrom() != "" && !a.Repeat {
		r.approveForRest(t.readingKey(), approver)
		return ""
	}
	if d.GetForRun() && request.GetCanApproveForRun() {
		if len(missing) > 0 && r.s.session != nil {
			r.s.session.Grant(missing)
		}
		if t.approval {
			r.approveForRest(t.def.Name, approver)
		}
	}
	return ""
}

// readsFrom returns the service's name when it says the tool only reads, so all its reading may be
// approved at once; empty for a tool that spends money or writes to people.
func (t tool) readsFrom() string {
	if t.server == "" || t.risk != tools.RiskOnlyReads || !t.approval || t.money() || slices.Contains(t.effects, "messages") {
		return ""
	}
	return visible(shown(t.server), maxTitle)
}

// readingKey names all the reading of the tool's service among the approved tools; no tool has such a name.
func (t tool) readingKey() string {
	return "reading from " + t.server
}

// approvedEarlier returns who approved the tool, or all its service's reading, for the rest of the run
// or the conversation.
func (r *run) approvedEarlier(t tool) (string, bool) {
	keys := []string{t.def.Name}
	if t.readsFrom() != "" {
		keys = append(keys, t.readingKey())
	}
	for _, key := range keys {
		if by, ok := r.sensitive.forRun[key]; ok {
			return by, true
		}
		if r.s.session != nil {
			if by, ok := r.s.session.ToolApproved(key); ok {
				return by, true
			}
		}
	}
	return "", false
}

// approveForRest approves a tool, or all reading of a service, for the rest of the run and conversation.
func (r *run) approveForRest(key, approver string) {
	r.sensitive.forRun[key] = approver + " (for the rest of the run)"
	if r.s.session != nil {
		r.s.session.ApproveTool(key, approver+" (for the rest of the conversation)")
	}
}

// asks writes what the person is asked to allow, in plain words.
func asks(missing []tools.Need) string {
	words := make([]string, 0, len(missing))
	for _, n := range missing {
		if !slices.Contains(words, n.Words) {
			words = append(words, n.Words)
		}
	}
	return strings.Join(words, "; ")
}

// onlyEveryTime reports whether everything missing is asked about on every call, so it cannot be
// allowed for the rest of the run.
func onlyEveryTime(missing []tools.Need) bool {
	if len(missing) == 0 {
		return false
	}
	for _, n := range missing {
		if n.Kind != tools.NeedSecret && n.Kind != tools.NeedSystem && n.Kind != tools.NeedInstall {
			return false
		}
	}
	return true
}

// decline remembers a call the approver said no to, for every agent and crew agent of the run, and with
// forRun the whole tool.
func (r *run) decline(tool, hash string, forRun bool) {
	r.thinkHarder("the person said no")
	r.refused = true
	if r.crew == nil {
		r.s.tasks.Load().pause("the person said no to " + tool)
	}
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	r.s.declined[tool+"/"+hash] = true
	if forRun {
		r.s.blocked[tool] = true
	}
}

// declinedBefore says why a call is refused without asking, because the approver already said no to
// it, or to its tool for the rest of the run; "" when it may be asked about.
func (r *run) declinedBefore(tool, key string) string {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	switch {
	case r.s.blocked[tool]:
		return "every " + tool + " call was declined for the rest of this run, so it was not asked again. Tell the user it was declined"
	case r.s.declined[key]:
		return "this exact call was already declined in this run, so it was not asked again. Do not try it again; tell the user it was declined"
	}
	return ""
}

// canonical writes JSON arguments with sorted keys and no spaces, keeping numbers exactly, so the same
// call is recognised however the model spaced or ordered it.
func canonical(arguments string) string {
	d := json.NewDecoder(strings.NewReader(arguments))
	d.UseNumber()
	var v any
	if d.Decode(&v) != nil {
		return arguments
	}
	out, err := json.Marshal(v)
	if err != nil {
		return arguments
	}
	return string(out)
}

// reserveApproval counts one more approval for the whole run, or reports that the cap is reached.
func (r *run) reserveApproval() bool {
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	if r.s.asked >= maxApprovalsPerRun {
		return false
	}
	r.s.asked++
	return true
}

// overLimit says why an amount breaks the tool's limits, or "" when it does not.
func (r *run) overLimit(t tool, amount *float64) string {
	if amount == nil {
		return ""
	}
	switch {
	case *amount < 0:
		return "the amount cannot be negative"
	case t.maxAmount != nil && *amount > *t.maxAmount:
		return fmt.Sprintf("the amount %s is over this tool's limit of %s per call", number(*amount), number(*t.maxAmount))
	case t.maxTotal != nil && r.sensitive.spent[t.def.Name]+*amount > *t.maxTotal:
		return fmt.Sprintf("the amount %s would take this run past its limit of %s for this tool (%s already used)",
			number(*amount), number(*t.maxTotal), number(r.sensitive.spent[t.def.Name]))
	}
	return ""
}

// amountOf reads the tool's amount argument, or says why it cannot.
func (t tool) amountOf(arguments string) (*float64, string) {
	if t.amount == "" {
		return nil, ""
	}
	var values map[string]any
	if err := json.Unmarshal([]byte(arguments), &values); err != nil {
		return nil, "the arguments cannot be read"
	}
	v, ok := values[t.amount].(float64)
	if !ok {
		return nil, fmt.Sprintf("the amount argument %q is missing or not a number", t.amount)
	}
	return &v, ""
}

// record writes a new action, outliving the run's context so a cancelled run is still recorded.
func (r *run) record(ctx context.Context, a actions.Action) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), writeTimeout)
	defer cancel()
	if err := r.actionLog.Create(ctx, a); err != nil {
		r.log.Error("action not recorded, so it was refused", "action", a.ID, "tool", a.Tool, "error", err)
		return err
	}
	r.log.Info("action", "action", a.ID, "tool", a.Tool, "status", string(a.Status), "arguments_sha256", a.ArgumentsHash, "reason", a.Reason)
	return nil
}

// move records one step of an action; if it cannot be written, the sweep later marks a running
// action unknown, so it is never lost.
func (r *run) move(a actions.Action, from actions.Status, c actions.Change) bool {
	ctx, cancel := context.WithTimeout(context.Background(), writeTimeout)
	defer cancel()
	moved, err := r.actionLog.Move(ctx, a.ID, []actions.Status{from}, c)
	switch {
	case err != nil:
		r.log.Error("action step not recorded", "action", a.ID, "tool", a.Tool, "status", string(c.Status), "error", err)
	case !moved:
		r.log.Warn("action step skipped: the action had already moved on", "action", a.ID, "tool", a.Tool, "status", string(c.Status))
	default:
		if c.Status == actions.Failed {
			r.log.Warn("action", "action", a.ID, "tool", a.Tool, "status", string(c.Status), "error", clean(c.Error, maxLoggedError))
			break
		}
		r.log.Info("action", "action", a.ID, "tool", a.Tool, "status", string(c.Status), "approver", c.Approver, "reason", c.Reason)
	}
	return moved && err == nil
}

// summary describes a call in plain words from its arguments alone, e.g. send_money(amount=5000, to="Ada").
func summary(name, arguments string) string {
	var values map[string]json.RawMessage
	if err := json.Unmarshal([]byte(arguments), &values); err != nil {
		return name
	}
	keys := make([]string, 0, len(values))
	for k := range values {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+string(values[k]))
	}
	text := name + "(" + strings.Join(parts, ", ") + ")"
	if len(text) > maxSummary {
		text = tidy.Cut(text, maxSummary) + "…"
	}
	return text
}

// number writes an amount without needless decimals.
func number(v float64) string {
	return strings.TrimSuffix(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
}

// clean trims text from the client to a safe length for the log.
func clean(s string, n int) string {
	return tidy.Cut(strings.TrimSpace(s), n)
}
