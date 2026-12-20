package agents

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

// pendingSignIn is a find_tools call that waits for a sign-in until the step's other calls are done.
type pendingSignIn struct {
	index     int
	call      models.ToolCall
	arguments string
	service   string
	direct    bool
}

// later returns the service of this name that waits for a sign-in, if any.
func (r *run) later(name string) (laterService, bool) {
	at := slices.IndexFunc(r.spec.signInLater, func(l laterService) bool { return l.name == name })
	if at < 0 || r.signedIn[name] {
		return laterService{}, false
	}
	return r.spec.signInLater[at], true
}

// signInWanted returns the service a find_tools call needs a sign-in for: the one named, or named in what.
func (r *run) signInWanted(arguments string) string {
	var in struct {
		What    string `json:"what"`
		Service string `json:"service"`
	}
	if json.Unmarshal([]byte(arguments), &in) != nil {
		return ""
	}
	if _, ok := r.later(in.Service); ok {
		return in.Service
	}
	if in.Service != "" {
		return ""
	}
	for _, w := range strings.FieldsFunc(strings.ToLower(in.What), func(c rune) bool {
		return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_')
	}) {
		for _, l := range r.spec.signInLater {
			if strings.ToLower(l.name) == w && !r.signedIn[l.name] {
				return l.name
			}
		}
	}
	return ""
}

// signInAndFind signs in to a service the model needs, then searches its tools.
func (r *run) signInAndFind(ctx context.Context, c models.ToolCall, arguments, name string) models.Message {
	if note, ok := r.signIn(ctx, name); !ok {
		return toolOutput(c, note)
	}
	return r.findToolsCall(ctx, c, arguments)
}

// callAfterSignIn signs in to the service of a tool the model called directly, then runs the call.
func (r *run) callAfterSignIn(ctx context.Context, c models.ToolCall, name string) models.Message {
	if note, ok := r.signIn(ctx, name); !ok {
		return toolOutput(c, note)
	}
	t, known := r.spec.tools[c.Name]
	if !known {
		return toolError(c, fmt.Sprintf("there is no tool named %q; %s is signed in now, so call find_tools to find its tools", c.Name, name))
	}
	asked, why := t.takeWhy(c.Arguments)
	arguments, err := t.checkArguments(asked)
	if err != nil {
		return toolError(c, err.Error())
	}
	r.toolCalls++
	r.usedTool(c.Name)
	r.load(c.Name)
	if t.sensitive() {
		return r.sensitiveCall(ctx, c, t, arguments, nil, why)
	}
	return r.callTool(ctx, c, t, arguments)
}

// laterOf returns the waiting service a tool name belongs to.
func (r *run) laterOf(toolName string) string {
	for _, l := range r.spec.signInLater {
		if strings.HasPrefix(toolName, l.name+"__") && !r.signedIn[l.name] {
			return l.name
		}
	}
	return ""
}

// signIn asks the person to sign in to a service the model needs and adds its tools; false with a note for the model when it could not.
//
// It runs after the step's other calls, so the tools change while nothing reads them, and asks at most once a run.
func (r *run) signIn(ctx context.Context, name string) (string, bool) {
	l, _ := r.later(name)
	if r.declined == nil {
		r.declined = map[string]bool{}
	}
	if r.declined[name] {
		return notSignedIn(name), false
	}
	wait := r.clock.left() - r.spec.timeout*30/100
	if wait <= 0 {
		r.declined[name] = true
		return notSignedIn(name), false
	}
	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	ask := func(a tools.SignInAsk) error {
		event := tools.SignInEvent(a)
		event.Message = fmt.Sprintf("To do this I need you to sign in to %s. Open the link to sign in; I'll carry on "+
			"as soon as you're done.", shown(name))
		return r.emit(ctx, &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_SignInRequired{SignInRequired: event}})
	}
	began := time.Now()
	err := l.box.SignInFor(waitCtx, l.need, ask)
	var made []tools.Tool
	if err == nil {
		made, err = l.box.BuildMCP(ctx, l.server, r.s.session)
	}
	var parsed []tool
	if err == nil {
		parsed, err = fromToolbox(made, l.approval)
	}
	for i := range parsed {
		if err == nil {
			err = parsed[i].obey(l.policy)
		}
	}
	if err != nil {
		r.declined[name] = true
		why := err.Error()
		if errors.Is(err, context.DeadlineExceeded) {
			why = fmt.Sprintf("nobody signed in to %s within %s, the time this run could give it", name, time.Since(began).Round(time.Second))
		}
		r.log.Warn("a service the agent needed could not be signed in to; the agent carries on without it",
			"service", name, "for_developer", why)
		setup := (*tools.SetupProblem)(nil)
		cannot := errors.As(err, &setup)
		person := fmt.Sprintf("Signing in to %s didn't finish, so I'll carry on without it.", shown(name))
		if cannot {
			why = setup.Details
			person = fmt.Sprintf("I can't sign you in to %s right now, so I'll carry on without it.", shown(name))
		}
		_ = r.emit(ctx, &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Progress{Progress: &agentosv1.Progress{
			Kind: agentosv1.ProgressKind_PROGRESS_KIND_SERVICE_UNAVAILABLE, RunId: r.id, ParentRunId: r.parentID,
			Message: person, ForDeveloper: fmt.Sprintf("%s was not signed in to: %s", name, why),
		}}})
		if cannot {
			return cannotSignIn(name), false
		}
		return notSignedIn(name), false
	}
	r.addService(name, parsed)
	r.log.Info("signed in to a service when the agent needed it", "service", name, "tools", len(parsed))
	return "", true
}

// addService adds a signed-in service's tools to new copies of the run's tools, so crew agents keep theirs.
func (r *run) addService(name string, parsed []tool) {
	all := maps.Clone(r.spec.tools)
	defs := slices.Clone(r.spec.defs)
	for _, p := range parsed {
		if _, taken := all[p.def.Name]; !taken {
			all[p.def.Name] = p
			defs = append(defs, p.def)
		}
	}
	r.spec.tools, r.spec.defs = all, defs
	r.spec.indexTools()
	if r.signedIn == nil {
		r.signedIn = map[string]bool{}
	}
	r.signedIn[name] = true
}

// notSignedIn tells the model a service cannot be used in this run.
func notSignedIn(name string) string {
	text, _ := json.Marshal(map[string]any{"found": []foundTool{}, "note": fmt.Sprintf("The person did not sign in to "+
		"%s, so its tools cannot be used now. Do not ask again in this task. Tell them plainly what you could not do "+
		"because of it, and answer with what you can do without it.", name)})
	return string(text)
}

// cannotSignIn tells the model a service cannot be signed in to in this run.
func cannotSignIn(name string) string {
	text, _ := json.Marshal(map[string]any{"found": []foundTool{}, "note": fmt.Sprintf("Signing in to %s is not possible "+
		"right now, so its tools cannot be used. Do not try again in this task. Tell the person plainly what you could not "+
		"do because of it, and answer with what you can do without it.", name)})
	return string(text)
}

// laterNote describes the services that wait for a sign-in, for the services note.
func (r *run) laterNote() string {
	var b strings.Builder
	for _, l := range r.spec.signInLater {
		b.WriteString("\n- " + l.name + ": " + r.newNote(l.name))
		if l.about != "" {
			b.WriteString(strings.TrimSuffix(l.about, ".") + ". ")
		}
		fmt.Fprintf(&b, "Needs the person to sign in first. Only when you need it, call find_tools with service %q; "+
			"they are asked to sign in and its tools are found.", l.name)
	}
	return b.String()
}
