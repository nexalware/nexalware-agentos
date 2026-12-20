package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/toolsearch"
)

const (
	maxConnectable = 500
	maxAbout       = 500
	mostOffered    = 3
	offerPrefix    = "connect:"
)

// connectable is a service the person could connect.
type connectable struct {
	name  string
	about string
}

// canBeConnected is a connectable service as find_tools returns it.
type canBeConnected struct {
	Service string `json:"service"`
	About   string `json:"about,omitempty"`
}

// parseConnectable checks the services the person could connect and skips those the agent already has.
func (s *spec) parseConnectable(a *agentosv1.AgentSpec) error {
	list := a.GetCanBeConnected()
	if len(list) == 0 {
		return nil
	}
	if a.GetFindTools() == agentosv1.FindTools_FIND_TOOLS_NEVER {
		return bad("can_be_connected needs find_tools, which is turned off for this agent; remove one of the two")
	}
	if len(list) > maxConnectable {
		return bad("can_be_connected may have at most %d services", maxConnectable)
	}
	have := map[string]bool{}
	for _, t := range s.tools {
		have[t.server] = true
	}
	for _, l := range s.signInLater {
		have[l.name] = true
	}
	seen := map[string]bool{}
	for _, c := range list {
		name, about := c.GetName(), strings.TrimSpace(c.GetAbout())
		switch {
		case !namePattern.MatchString(name):
			return bad("can_be_connected: a service's name must be 1-64 letters, digits, - or _")
		case seen[name]:
			return bad("can_be_connected: %q is listed twice", name)
		case about == "" || len(about) > maxAbout:
			return bad("can_be_connected: %q needs an about of at most %d bytes saying what it is for", name, maxAbout)
		}
		seen[name] = true
		if !have[name] {
			s.connectable = append(s.connectable, connectable{name: name, about: about})
		}
	}
	return nil
}

// connectableDocs returns the connectable services as the search sees them.
func (s *spec) connectableDocs() []toolsearch.Doc {
	docs := make([]toolsearch.Doc, 0, len(s.connectable))
	for _, c := range s.connectable {
		docs = append(docs, toolsearch.Doc{Name: offerPrefix + c.name, Group: c.name, Title: c.name, Description: c.about})
	}
	return docs
}

// canConnect returns the connectable service of this name, if any.
func (s *spec) canConnect(name string) (connectable, bool) {
	at := slices.IndexFunc(s.connectable, func(c connectable) bool { return c.name == name })
	if at < 0 {
		return connectable{}, false
	}
	return s.connectable[at], true
}

// connectableOf returns the connectable service a tool name belongs to.
func (s *spec) connectableOf(toolName string) string {
	for _, c := range s.connectable {
		if strings.HasPrefix(toolName, c.name+"__") {
			return c.name
		}
	}
	return ""
}

// describeConnectable returns these services as find_tools shows them.
func (s *spec) describeConnectable(names []string) []canBeConnected {
	var out []canBeConnected
	for _, name := range names {
		if c, ok := s.canConnect(name); ok {
			out = append(out, canBeConnected{Service: c.name, About: c.about})
		}
	}
	return out
}

// alsoFits returns connectable services that fit a search as well as the tools found.
func (r *run) alsoFits(what string) []string {
	return servicesIn(r.spec.offers.Search(what, foundPerSearch, func(name string) bool {
		return strings.HasPrefix(name, offerPrefix) || r.mayFind(name)
	}))
}

// onlyFits returns the connectable services that fit a search no tool fits.
func (r *run) onlyFits(what string) []string {
	hits := r.spec.offers.Search(what, mostOffered, func(name string) bool { return strings.HasPrefix(name, offerPrefix) })
	return servicesIn(slices.DeleteFunc(hits, func(h toolsearch.Hit) bool { return h.Score < pickedShare*hits[0].Score }))
}

// servicesIn returns the services among search hits.
func servicesIn(hits []toolsearch.Hit) []string {
	var names []string
	for _, h := range hits {
		if name, ok := strings.CutPrefix(h.Name, offerPrefix); ok {
			names = append(names, name)
		}
	}
	return names
}

// askedFor returns the connectable services a search names, or that fit it and the person named.
func (r *run) askedFor(what string, fits []string) []string {
	var names []string
	for _, c := range r.spec.connectable {
		if mentions(what, c.name) || (mentions(r.asked, c.name) && slices.Contains(fits, c.name)) {
			names = append(names, c.name)
		}
	}
	return names
}

// mentions reports whether a text has a service's name in it as whole words.
func mentions(text, name string) bool {
	plain := func(s string) string {
		return " " + strings.Join(strings.FieldsFunc(strings.ToLower(s), func(c rune) bool {
			return !unicode.IsLetter(c) && !unicode.IsDigit(c)
		}), " ") + " "
	}
	return strings.Contains(plain(text), plain(name))
}

// offerToConnect tells the app which services the task needs, and the model what to say.
func (r *run) offerToConnect(ctx context.Context, c models.ToolCall, names []string) models.Message {
	r.tellToConnect(ctx, names)
	text, _ := json.Marshal(struct {
		Found   []foundTool      `json:"found"`
		Connect []canBeConnected `json:"can_be_connected"`
		Note    string           `json:"note"`
	}{[]foundTool{}, r.spec.describeConnectable(names), "The person has not connected this yet, so you cannot use it in " +
		"this task. Do not search for it again. Tell them plainly that it has to be connected for this and that they can " +
		"ask again after that, and do whatever else you can without it."})
	return toolOutput(c, string(text))
}

// missing returns the connectable services both the person and the answer name, when no tool did any
// work: the model said to connect one without the search that shows the button.
func (r *run) missing(answer string) []string {
	if r.didWork() {
		return nil
	}
	var names []string
	for _, c := range r.spec.connectable {
		if mentions(r.asked, c.name) && mentions(answer, c.name) {
			names = append(names, c.name)
		}
	}
	return names
}

// tellToConnect tells the app which services the task needs, once each.
func (r *run) tellToConnect(ctx context.Context, names []string) {
	for _, name := range names {
		if r.offered[name] {
			continue
		}
		if r.offered == nil {
			r.offered = map[string]bool{}
		}
		r.offered[name] = true
		r.log.Info("the agent needs a service the person has not connected", "service", name)
		_ = r.emit(ctx, &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Progress{Progress: &agentosv1.Progress{
			Kind: agentosv1.ProgressKind_PROGRESS_KIND_SERVICE_CAN_BE_CONNECTED, RunId: r.id, ParentRunId: r.parentID,
			Service: name, Message: fmt.Sprintf("I could do this with %s. Connect it, then ask me again.", shown(name)),
		}}})
	}
}

// serviceNames returns the agent's services, signed in or not.
func (r *run) serviceNames() []string {
	names := []string{}
	for _, s := range r.services() {
		names = append(names, s.name)
	}
	for _, l := range r.spec.signInLater {
		if !slices.Contains(names, l.name) {
			names = append(names, l.name)
		}
	}
	slices.Sort(names)
	return names
}

// markNew marks the services the conversation's last run did not have.
func (r *run) markNew(before []string) {
	r.fresh = map[string]bool{}
	for _, name := range r.serviceNames() {
		if !slices.Contains(before, name) {
			r.fresh[name] = true
		}
	}
}

// newNote tells the model a service was connected since the conversation's last message.
func (r *run) newNote(name string) string {
	if !r.fresh[name] {
		return ""
	}
	return "NEW, connected since the last message; ignore anything earlier that says it is not connected. "
}
