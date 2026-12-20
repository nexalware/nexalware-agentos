package agents

import (
	"context"
	"errors"
	"maps"
	"math"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

// Kinds of run in the owner's log.
const (
	kindAgent     = "agent"
	kindTool      = "agent_tool"
	kindCrewAgent = "crew_agent"
)

// runRecord is one run in the owner's log: what it did and cost, and the runs it started. It never
// holds message content or tool arguments.
//
// Fields:
//
//	Kind: agent for the run the SDK started, agent_tool for an agent used as a tool, crew agent for a crew agent.
//	Outcome: ok or failed for agents; done, failed or cancelled for crew agents.
//	Reason: A stable code when the run failed, e.g. upstream_unavailable or timeout.
//	Millis: How long the run took, in milliseconds.
//	CostUSD: This run's own cost, without the runs it started, rounded to a millionth of a dollar.
//	Team: The agents used as tools and the crew agents this run started, in the order they ended.
type runRecord struct {
	Run       string         `json:"run"`
	Agent     string         `json:"agent"`
	Kind      string         `json:"kind"`
	Model     string         `json:"model,omitempty"`
	Outcome   string         `json:"outcome"`
	Reason    string         `json:"reason,omitempty"`
	Steps     int            `json:"steps"`
	ToolCalls int            `json:"tool_calls"`
	Tools     map[string]int `json:"tools,omitempty"`
	Millis    int64          `json:"duration_ms"`
	CostUSD   float64        `json:"cost_usd"`
	Team      []runRecord    `json:"team,omitempty"`
}

// begin notes when the run started, once.
func (r *run) begin() {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.began.IsZero() {
		r.began = time.Now()
	}
}

// usedTool counts a call of a tool by name.
func (r *run) usedTool(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.tools == nil {
		r.tools = map[string]int{}
	}
	r.tools[name]++
}

// didWork reports whether the run used any tool besides looking for tools.
func (r *run) didWork() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for name := range r.tools {
		if name != findToolsName {
			return true
		}
	}
	return false
}

// adopt adds a finished run this run started to its team.
func (r *run) adopt(s runRecord) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.subRuns = append(r.subRuns, s)
}

// summarize describes the run as it ended.
func (r *run) summarize(kind, outcome, reason string) runRecord {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := runRecord{
		Run: r.id, Agent: r.spec.name, Kind: kind, Model: r.model, Outcome: outcome, Reason: reason,
		Steps: r.steps, ToolCalls: r.toolCalls, Tools: maps.Clone(r.tools), CostUSD: dollars(r.cost),
		Team: append([]runRecord(nil), r.subRuns...),
	}
	if !r.began.IsZero() {
		s.Millis = time.Since(r.began).Milliseconds()
	}
	return s
}

// ended writes the run's one log line and returns its runRecord for the run that started it. The line
// of the run the SDK started carries the totals of every run in it and the whole tree.
func (r *run) ended(kind, outcome, reason string, incomplete bool) runRecord {
	s := r.summarize(kind, outcome, reason)
	attrs := []any{"kind", s.Kind, "outcome", s.Outcome, "steps", s.Steps, "tool_calls", s.ToolCalls,
		"duration_ms", s.Millis, "model", s.Model}
	if s.Reason != "" {
		attrs = append(attrs, "reason", s.Reason)
	}
	if len(s.Tools) > 0 {
		attrs = append(attrs, "tools", s.Tools)
	}
	usage, cost, known := r.usage, r.cost, r.costKnown
	if kind == kindAgent {
		r.s.mu.Lock()
		usage, cost, known = r.s.usage, r.s.cost, r.s.costKnown
		r.s.mu.Unlock()
	}
	attrs = append(attrs, "input_tokens", usage.InputTokens, "output_tokens", usage.OutputTokens,
		"cost_usd", dollars(cost), "cost_known", known, "incomplete", incomplete)
	if r.labels.User != "" {
		attrs = append(attrs, "user", r.labels.User)
	}
	if r.toolTokens > 0 {
		attrs = append(attrs, "tool_tokens", r.toolTokens)
	}
	for _, list := range []struct {
		name  string
		tools []string
	}{{"tools_picked", r.picked}, {"tools_ready", r.ready}, {"tools_found", r.found}} {
		if len(list.tools) > 0 {
			attrs = append(attrs, list.name, list.tools)
		}
	}
	if len(s.Team) > 0 {
		attrs = append(attrs, "runs_started", countRuns(s.Team), "team", s.Team)
	}
	r.log.Info("agent run ended", attrs...)
	return s
}

// dollars rounds a cost to a millionth of a dollar for the log.
func dollars(cost float64) float64 {
	return math.Round(cost*1e6) / 1e6
}

// countRuns counts the runs in a team, at every depth.
func countRuns(team []runRecord) int {
	n := len(team)
	for _, s := range team {
		n += countRuns(s.Team)
	}
	return n
}

// reasonOf names why a run failed with a stable code, never the error's text.
func reasonOf(ctx context.Context, err error) string {
	switch {
	case errors.Is(context.Cause(ctx), errCancelled):
		return "cancelled"
	case errors.Is(context.Cause(ctx), errTimedOut) || errors.Is(err, context.DeadlineExceeded):
		return "timeout"
	}
	if e, ok := models.AsError(err); ok {
		return string(e.Code)
	}
	return "error"
}
