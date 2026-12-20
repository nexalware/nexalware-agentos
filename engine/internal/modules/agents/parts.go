package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/tidy"
)

const (
	readMoreName     = "read_more"
	planShare        = 0.8
	partShare        = 0.5
	fewestTokens     = 400
	smallestShown    = 1000
	mostFits         = 8
	readMoreArgument = `{"type":"object","properties":{` +
		`"result":{"type":"string","minLength":1,"description":"The result's name, e.g. result1."},` +
		`"part":{"type":"integer","minimum":1,"description":"The part to read."},` +
		`"notes":{"type":"string","minLength":1,"maxLength":4000,"description":"What you found so far that matters for the task, in your own words; the parts you read are replaced by these notes."}},` +
		`"required":["result","part","notes"],"additionalProperties":false}`
)

var narrowSettings = []string{"after", "before", "cursor", "direction", "from", "level", "limit", "page", "page_size",
	"per_page", "query", "since", "state", "status", "to", "until"}

var readMoreDef, readMoreTool = readMoreDefinition()

// readMoreDefinition describes read_more and compiles its schema.
func readMoreDefinition() (models.ToolDef, tool) {
	def := models.ToolDef{
		Name: readMoreName,
		Description: "Reads the next part of a tool result that was too big for the AI plan at once. Write your notes on " +
			"what you read so far; the parts you read are replaced by them.",
	}
	schema, raw, err := compileSchema(readMoreArgument)
	if err != nil {
		panic(err)
	}
	def.Parameters = raw
	return def, tool{def: def, schema: schema}
}

// plan is what a run learned about its AI plan: the tokens one request may have, and tokens per character.
type plan struct {
	allowed int
	perChar float64
}

// stashed is a tool result kept by the engine and shown in parts.
type stashed struct {
	parts  []string
	shown  map[int]string
	callID string
}

// drop replaces a tool result already in the conversation.
type drop struct {
	callID string
	text   string
}

// tooBigForPlan reports a request the AI plan refused for its size, with the plan's limit and the request's size.
func tooBigForPlan(err error) (int, int, bool) {
	e, ok := models.AsError(err)
	if !ok || e.PlanAllowed <= 0 || e.PlanAsked <= e.PlanAllowed {
		return 0, 0, false
	}
	return e.PlanAllowed, e.PlanAsked, true
}

// size returns how many characters a request with these messages sends.
func (r *run) size(messages []models.Message) int {
	n := 0
	for _, m := range messages {
		for _, p := range m.Parts {
			n += len(p.Text)
		}
		for _, c := range m.ToolCalls {
			n += len(c.Name) + len(c.Arguments)
		}
	}
	for _, d := range r.toolDefs() {
		n += len(d.Name) + len(d.Description) + len(d.Parameters)
	}
	return n
}

// learnPlan remembers the plan's limit and how many tokens a character costs, from a refused request.
func (r *run) learnPlan(messages []models.Message, allowed, asked int) {
	if chars := r.size(messages); chars > 0 {
		r.plan = &plan{allowed: allowed, perChar: float64(asked) / float64(chars)}
	}
}

// overPlan reports whether the next request would be more than the plan takes at once.
func (r *run) overPlan(messages []models.Message) bool {
	return r.plan != nil && float64(r.size(messages))*r.plan.perChar > float64(r.plan.allowed)*planShare
}

// fitResults makes the biggest tool result fit the plan: by asking the tool for less when it can, else in parts.
func (r *run) fitResults(ctx context.Context, messages []models.Message) bool {
	if r.plan == nil || r.fits >= mostFits {
		return false
	}
	at := -1
	for i, m := range messages {
		if m.Role == models.RoleTool && len(m.Text()) >= smallestShown && (at < 0 || len(m.Text()) > len(messages[at].Text())) {
			at = i
		}
	}
	if at < 0 {
		return false
	}
	r.fits++
	text := messages[at].Text()
	tokens := int(float64(len(text)) * r.plan.perChar)
	others := float64(r.size(messages)-len(text)) * r.plan.perChar
	room := float64(r.plan.allowed)*planShare - others
	if room < fewestTokens {
		return false
	}
	name := toolOf(messages, messages[at].ToolCallID)
	if settings := r.narrowable(name); len(settings) > 0 && !r.narrowed[name] {
		if r.narrowed == nil {
			r.narrowed = map[string]bool{}
		}
		r.narrowed[name] = true
		r.log.Warn("a tool result was more than the AI plan takes at once; the model was asked to call it for less",
			"tool", name, "tokens", tokens, "plan", r.plan.allowed)
		messages[at].Parts = []models.Part{{Text: fmt.Sprintf("Not shown: this result was about %d tokens, more than the "+
			"AI plan of this app takes at once. Call %s again for less with its %s settings, for example only the newest "+
			"or the last few items.", tokens, name, strings.Join(settings, ", "))}}
		return true
	}
	if _, own := r.spec.tools[readMoreName]; own {
		return false
	}
	size := int(room * partShare / r.plan.perChar)
	if id, part, ok := r.stashedPart(messages[at].ToolCallID); ok {
		st := r.stash[id]
		rest := splitParts(strings.Join(st.parts[part-1:], ""), size)
		if len(rest) < 2 && len(st.parts[part-1:]) < 2 {
			return false
		}
		st.parts = append(st.parts[:part-1:part-1], rest...)
		messages[at].Parts = []models.Part{{Text: partText(id, st.parts, part)}}
		r.log.Warn("a part of a tool result was split smaller to fit the AI plan", "tool", name, "parts", len(st.parts))
		return true
	}
	parts := splitParts(text, size)
	if len(parts) < 2 {
		return false
	}
	if r.stash == nil {
		r.stash = map[string]*stashed{}
	}
	id := fmt.Sprintf("result%d", len(r.stash)+1)
	r.stash[id] = &stashed{parts: parts, shown: map[int]string{1: messages[at].ToolCallID}, callID: messages[at].ToolCallID}
	messages[at].Parts = []models.Part{{Text: partText(id, parts, 1)}}
	developer := fmt.Sprintf("the result of %s is about %d tokens, but the AI plan takes %d at once, so the agent reads it "+
		"in %d parts. A higher plan avoids this.", name, tokens, r.plan.allowed, len(parts))
	r.log.Warn("a tool result is read in parts", "tool", name, "parts", len(parts), "for_developer", developer)
	if !r.toldParts {
		r.toldParts = true
		_ = r.emit(ctx, &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Progress{Progress: &agentosv1.Progress{
			Kind: agentosv1.ProgressKind_PROGRESS_KIND_WORKING_IN_PARTS, RunId: r.id, ParentRunId: r.parentID, Tool: name,
			Message: "This one is big, so I'm going through it in parts. It may take a few minutes.", ForDeveloper: developer,
		}}})
	}
	return true
}

// stashedPart returns the stashed result and part a tool message shows.
func (r *run) stashedPart(callID string) (string, int, bool) {
	for id, st := range r.stash {
		for part, shownIn := range st.shown {
			if shownIn == callID {
				return id, part, true
			}
		}
	}
	return "", 0, false
}

// narrowable returns the settings a tool has for asking for less.
func (r *run) narrowable(name string) []string {
	t, ok := r.spec.tools[name]
	if !ok {
		return nil
	}
	var schema struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(t.def.Parameters, &schema) != nil {
		return nil
	}
	var found []string
	for p := range schema.Properties {
		if slices.Contains(narrowSettings, strings.ToLower(p)) {
			found = append(found, p)
		}
	}
	sort.Strings(found)
	return found
}

// toolOf returns the tool whose call has this id.
func toolOf(messages []models.Message, callID string) string {
	for _, m := range messages {
		for _, c := range m.ToolCalls {
			if c.ID == callID {
				return c.Name
			}
		}
	}
	return ""
}

// splitParts splits text into parts of at most size characters, between lines where it can.
func splitParts(text string, size int) []string {
	size = max(size, 200)
	var parts []string
	var cur strings.Builder
	for _, line := range strings.SplitAfter(text, "\n") {
		for len(line) > size {
			cut := len(tidy.Cut(line, size))
			if cur.Len() > 0 {
				parts = append(parts, cur.String())
				cur.Reset()
			}
			parts = append(parts, line[:cut])
			line = line[cut:]
		}
		if cur.Len()+len(line) > size {
			parts = append(parts, cur.String())
			cur.Reset()
		}
		cur.WriteString(line)
	}
	if cur.Len() > 0 {
		parts = append(parts, cur.String())
	}
	return parts
}

// partText is one part of a stashed result, with how to read the next.
func partText(id string, parts []string, n int) string {
	if n == len(parts) {
		return fmt.Sprintf("%s\n[Part %d of %d of %s: the last part.]", parts[n-1], n, len(parts), id)
	}
	return fmt.Sprintf("%s\n[Part %d of %d of %s. Note what matters for the task, then call read_more with result %q, "+
		"part %d and your notes to read on.]", parts[n-1], n, len(parts), id, id, n+1)
}

// engineReads reports whether a call is to the engine's read_more, not a tool of the developer's with that name.
func (r *run) engineReads(name string) bool {
	_, own := r.spec.tools[readMoreName]
	return name == readMoreName && len(r.stash) > 0 && !own
}

// readMore shows a part of a stashed result and replaces the parts read before with the model's notes.
func (r *run) readMore(c models.ToolCall, arguments string) models.Message {
	var in struct {
		Result string `json:"result"`
		Part   int    `json:"part"`
		Notes  string `json:"notes"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return toolError(c, err.Error())
	}
	s, ok := r.stash[in.Result]
	if !ok {
		return toolError(c, fmt.Sprintf("there is no result named %q", in.Result))
	}
	if in.Part < 1 || in.Part > len(s.parts) {
		return toolError(c, fmt.Sprintf("%s has parts 1 to %d", in.Result, len(s.parts)))
	}
	for part, callID := range s.shown {
		r.drops = append(r.drops, drop{callID: callID, text: fmt.Sprintf("[Part %d of %d of %s was read here. Notes "+
			"written after it: %s]", part, len(s.parts), in.Result, in.Notes)})
	}
	s.shown = map[int]string{in.Part: c.ID}
	return toolOutput(c, partText(in.Result, s.parts, in.Part))
}

// applyDrops replaces the parts already read with the model's notes.
func (r *run) applyDrops(messages []models.Message) {
	for _, d := range r.drops {
		for i := range messages {
			if messages[i].Role == models.RoleTool && messages[i].ToolCallID == d.callID {
				messages[i].Parts = []models.Part{{Text: d.text}}
			}
		}
	}
	r.drops = nil
}
