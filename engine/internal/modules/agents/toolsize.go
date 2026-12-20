package agents

import (
	"cmp"
	"fmt"
	"maps"
	"slices"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

const (
	mostReady       = 15
	mostReadyTokens = 3000
)

// tooManyToolsForPerson tells the person the app sends more tools than its AI can read.
const tooManyToolsForPerson = "I have too many tools switched on to answer this, so I had to stop. " +
	"Please ask the app's team to turn some off."

// tokensOf estimates the tokens of a tool's description.
func tokensOf(d models.ToolDef) int {
	return (len(d.Name) + len(d.Description) + len(d.Parameters)) / charsPerToken
}

// readyMostUsed sends each service's most-used tools from the start, taking turns between services.
func (r *run) readyMostUsed() {
	if !r.spec.findTools {
		return
	}
	services := r.services()
	tokens := 0
	for rank, more := 0, true; more; rank++ {
		more = false
		for _, s := range services {
			top := r.s.counts.Top(r.spec.lists[s.name])
			if rank >= len(top) {
				continue
			}
			more = true
			name := top[rank]
			if !r.mayFind(name) || slices.Contains(r.loaded, name) {
				continue
			}
			size := tokensOf(r.spec.tools[name].def)
			if len(r.ready) >= mostReady || tokens+size > mostReadyTokens {
				continue
			}
			r.ready = append(r.ready, name)
			tokens += size
		}
	}
}

// dropReady stops sending the most-used tools the run did not use; false when there were none.
func (r *run) dropReady() bool {
	if len(r.ready) == 0 {
		return false
	}
	ready := r.ready
	r.ready = nil
	dropped := 0
	for _, name := range ready {
		if r.tools[name] > 0 || slices.Contains(r.found, name) {
			r.load(name)
			continue
		}
		dropped++
	}
	if dropped > 0 {
		r.log.Info("the most-used tools were left out to make the request smaller", "tools", dropped)
	}
	return dropped > 0
}

// countUse counts a service's tool that ran towards its most-used tools.
func (r *run) countUse(t tool) {
	if t.heldBack() {
		r.s.counts.Used(r.spec.lists[t.server], t.def.Name, r.labels.User)
	}
}

// tooBig returns the size of a request refused as too big, and the most that fits.
func tooBig(err error) (*models.Error, int, int, bool) {
	e, ok := models.AsError(err)
	if !ok {
		return nil, 0, 0, false
	}
	if e.ReadsAtMost > 0 {
		return e, int(e.NeedsTokens), int(e.ReadsAtMost), true
	}
	if allowed, asked, ok := tooBigForPlan(err); ok {
		return e, asked, allowed, true
	}
	return nil, 0, 0, false
}

// explainSize names the tools as the cause when they are most of a request that is too big.
func (r *run) explainSize(err error) error {
	e, asked, most, ok := tooBig(err)
	if !ok {
		return err
	}
	total, count := 0, map[string]int{}
	size := map[string]int{}
	for _, d := range r.toolDefs() {
		n := tokensOf(d)
		total += n
		from := r.spec.tools[d.Name].server
		size[from] += n
		count[from]++
	}
	if total*2 < asked {
		return err
	}
	biggest := slices.MaxFunc(slices.Sorted(maps.Keys(size)), func(a, b string) int { return cmp.Compare(size[a], size[b]) })
	from := biggest
	if from == "" {
		from = "the agent's own tools"
	}
	advice := `Let the agent find tools (find_tools="always"), or turn some off with use_only_these_tools.`
	if r.spec.findTools {
		advice = "Give the agent fewer tools of its own, or fewer in always_show_these_tools."
	}
	explained := *e
	explained.Message = tooManyToolsForPerson
	explained.ForDeveloper = fmt.Sprintf("the tools sent with this request (about %s tokens) are most of it, and it is more than "+
		"fits at once (%s tokens). Biggest: %s (about %s tokens, %d tools). %s Details: %s", models.Thousands(total),
		models.Thousands(most), from, models.Thousands(size[biggest]), count[biggest], advice, e.ForDeveloper)
	return &explained
}
