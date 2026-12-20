package agents

import (
	"slices"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

// failuresBeforeThinking is how many failed tool calls make the agent think harder.
const failuresBeforeThinking = 2

// takeLead hands the rest of the run to the strongest model, once there are several tasks to lead.
func (r *run) takeLead() {
	if r.leading {
		return
	}
	r.leading = true
	r.thinkHarder("it leads several tasks")
}

// modelNow returns the model for the next step: the strongest while leading, unless the developer named one.
func (r *run) modelNow() string {
	if r.leading && r.spec.model == models.AgentAlias {
		return models.LeadAlias
	}
	return r.spec.model
}

// thinkHarder raises how hard the model thinks for the rest of the run. It is never lowered again,
// because each change makes the provider read the whole conversation anew at full price.
func (r *run) thinkHarder(why string) {
	if r.harder {
		return
	}
	r.harder = true
	r.log.Info("thinking harder for the rest of the run", "why", why)
}

// thinking returns how hard the model thinks on the next step.
func (r *run) thinking() models.Thinking {
	if r.harder {
		return models.ThinkHigh
	}
	return ""
}

// thinkBeforeRisk raises thinking from the start for an agent whose own tools spend money or write to people.
func (r *run) thinkBeforeRisk() {
	for _, t := range r.spec.tools {
		if t.money() || slices.Contains(t.effects, "messages") {
			r.thinkHarder("its tools spend money or write to people")
			return
		}
	}
}

// thinkBeforeDeleting raises thinking once the agent went looking for a tool that deletes.
func (r *run) thinkBeforeDeleting(name string) {
	if r.spec.tools[name].risk == tools.RiskDeletes {
		r.thinkHarder("it found a tool that deletes")
	}
}

// countFailures raises thinking after several tool calls failed.
func (r *run) countFailures(results []models.Message) {
	for _, m := range results {
		if m.IsError {
			r.failures++
		}
	}
	if r.failures >= failuresBeforeThinking {
		r.thinkHarder("several tool calls failed")
	}
}
