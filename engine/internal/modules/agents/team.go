package agents

import (
	"context"
	"encoding/json"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

// child prepares the run of an agent used as a tool: it starts fresh, with no memory of the
// conversation, and shares its parent's stream, clock, action log, approver and budget. Its time
// counts against the parent's timeout and its approvals use the parent's approval timeout.
func (r *run) child(sp spec) *run {
	id := newID("run")
	labels := r.labels
	labels.Run, labels.Agent = id, sp.name
	sp.timeout, sp.approvalTimeout = r.spec.timeout, r.spec.approvalTimeout
	return &run{
		id:         id,
		label:      r.label,
		parentID:   r.id,
		quiet:      true,
		started:    true,
		spec:       sp,
		labels:     labels,
		service:    r.service,
		log:        r.s.base.With("run", id, "agent", sp.name, "parent_run", r.id),
		s:          r.s,
		events:     r.events,
		clientDone: r.clientDone,
		clock:      r.clock,
		actionLog:  r.actionLog,
		sensitive:  newSensitive(),
		costKnown:  true,
	}
}

// callAgent runs an agent used as a tool on its task and returns its answer to the model; a child
// that fails returns an error the model can recover from, and never ends its parent's run.
func (r *run) callAgent(ctx context.Context, c models.ToolCall, sp spec, arguments string) models.Message {
	var in struct {
		Task string `json:"task"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return toolError(c, "the task could not be read")
	}
	child := r.child(sp)
	r.progress(ctx, agentosv1.ProgressKind_PROGRESS_KIND_TOOL_STARTED, c.Name, "Asked "+c.Name+" for help")
	child.log.Info("agent run started", "as_tool", c.Name)
	done, err := child.execute(ctx, models.Message{Role: models.RoleUser, Parts: []models.Part{{Text: in.Task}}})
	if err != nil {
		r.adopt(child.ended(kindTool, "failed", reasonOf(ctx, err), false))
		r.progress(ctx, agentosv1.ProgressKind_PROGRESS_KIND_TOOL_FINISHED, c.Name, c.Name+" could not finish")
		return toolError(c, c.Name+" could not finish: "+err.Error())
	}
	r.adopt(child.ended(kindTool, "ok", "", done.GetIncomplete()))
	r.progress(ctx, agentosv1.ProgressKind_PROGRESS_KIND_TOOL_FINISHED, c.Name, c.Name+" finished")
	output, _ := json.Marshal(done.GetText())
	return toolOutput(c, string(output))
}
