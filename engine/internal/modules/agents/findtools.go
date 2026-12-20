package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/toolsearch"
)

const (
	findToolsName      = "find_tools"
	manyTools          = 30
	manyToolTokens     = 15000
	charsPerToken      = 3
	foundPerSearch     = 5
	pickedPerMessage   = 8
	pickedLater        = 3
	mostLoaded         = 40
	pickedShare        = 0.35
	topicsPerService   = 6
	examplesPerService = 5
	firstLineLimit     = 200
	findToolsArgument  = `{"type":"object","properties":{` +
		`"what":{"type":"string","maxLength":500,"description":"What you want to do, in plain words, e.g. \"see why the last deployment failed\" or \"close a github issue\". Leave it out with service to see what that service has."},` +
		`"service":{"type":"string","maxLength":64,"description":"Only search this service, e.g. vercel."}},` +
		`"additionalProperties":false}`
)

var findToolsDef, findToolsTool = findToolsDefinition()

// findToolsDefinition describes find_tools and compiles its schema.
func findToolsDefinition() (models.ToolDef, tool) {
	def := models.ToolDef{
		Name: findToolsName,
		Description: "Finds tools you do not have yet among the services listed in your instructions. Describe the task; " +
			"the tools found are added for your next step, then call them as usual. Search again with other words when " +
			"nothing fits, or give only service to see what it has.",
		Parameters: json.RawMessage(findToolsArgument),
	}
	schema, raw, err := compileSchema(findToolsArgument)
	if err != nil {
		panic(err)
	}
	def.Parameters = raw
	return def, tool{def: def, schema: schema}
}

// heldBack reports whether the tool is found when needed instead of sent from the start.
func (t tool) heldBack() bool {
	return t.server != "" && !t.alwaysShow
}

// decideFindTools decides whether the agent holds tools back and builds their search.
func (s *spec) decideFindTools(setting agentosv1.FindTools) error {
	var held []string
	tokens := 0
	for _, def := range s.defs {
		if t := s.tools[def.Name]; t.heldBack() {
			held = append(held, def.Name)
			tokens += (len(def.Name) + len(def.Description) + len(def.Parameters)) / charsPerToken
		}
	}
	switch setting {
	case agentosv1.FindTools_FIND_TOOLS_NEVER:
		s.findTools = false
	case agentosv1.FindTools_FIND_TOOLS_WHEN_THERE_ARE_MANY:
		s.findTools = len(held) > manyTools || tokens > manyToolTokens || len(s.connectable) > 0
	default:
		s.findTools = len(held) > 0 || len(s.signInLater) > 0 || len(s.connectable) > 0
	}
	if !s.findTools {
		return nil
	}
	if _, taken := s.tools[findToolsName]; taken {
		return bad("%q is the name of the engine's own tool for finding tools; give your tool another name", findToolsName)
	}
	s.indexTools()
	return nil
}

// indexTools builds the searches over the tools held back and the services that could be connected.
func (s *spec) indexTools() {
	var docs []toolsearch.Doc
	byService := map[string][]toolsearch.Doc{}
	for _, def := range s.defs {
		if t := s.tools[def.Name]; t.heldBack() {
			doc := toolsearch.Doc{Name: def.Name, Group: t.server, Title: t.original, Description: t.summary,
				Parameters: string(t.def.Parameters)}
			docs = append(docs, doc)
			byService[t.server] = append(byService[t.server], doc)
		}
	}
	s.search = toolsearch.For(docs)
	s.lists = make(map[string]string, len(byService))
	for name, list := range byService {
		s.lists[name] = toolsearch.Fingerprint(list)
	}
	s.offers = nil
	if len(s.connectable) > 0 {
		s.offers = toolsearch.For(append(docs, s.connectableDocs()...))
	}
}

// load adds a held-back tool to the end of the tools sent.
func (r *run) load(name string) bool {
	t, ok := r.spec.tools[name]
	if !ok || !t.heldBack() || slices.Contains(r.loaded, name) || slices.Contains(r.ready, name) {
		return false
	}
	r.loaded = append(r.loaded, name)
	if len(r.loaded) > mostLoaded {
		r.loaded = r.loaded[len(r.loaded)-mostLoaded:]
	}
	return true
}

// pickFromConversation loads the conversation's earlier tools, in the same order so the provider's
// cache of the conversation still holds, or else those matching its first message.
func (r *run) pickFromConversation(input models.Message) {
	for _, name := range r.kept.Ready {
		if r.mayFind(name) {
			r.ready = append(r.ready, name)
		}
	}
	for _, name := range r.kept.Loaded {
		r.load(name)
	}
	for _, m := range r.history {
		for _, c := range m.ToolCalls {
			r.load(c.Name)
		}
	}
	if len(r.ready)+len(r.loaded) > 0 {
		r.pickMore(input.Text())
		return
	}
	r.pickFor(input.Text())
	r.readyMostUsed()
}

// pickMore loads tools for a later message only when it names their service: every new tool makes the
// provider read the whole conversation again at full price, and find_tools gets any other.
func (r *run) pickMore(text string) {
	named := func(name string) bool {
		return r.mayFind(name) && mentions(text, shown(r.spec.tools[name].server))
	}
	r.pick(text, pickedLater, named)
}

// pickFor loads the tools that best match a message.
func (r *run) pickFor(text string) {
	r.pick(text, pickedPerMessage, r.mayFind)
}

// pick loads up to most allowed tools that match a message.
func (r *run) pick(text string, most int, allow func(string) bool) {
	if !r.spec.findTools || strings.TrimSpace(text) == "" {
		return
	}
	r.asked = text
	hits := r.spec.search.Search(text, most, allow)
	for _, h := range hits {
		if h.Score >= pickedShare*hits[0].Score && r.load(h.Name) {
			r.picked = append(r.picked, h.Name)
		}
	}
}

// mayFind reports whether a search may return the tool.
func (r *run) mayFind(name string) bool {
	t, ok := r.spec.tools[name]
	return ok && t.heldBack()
}

// foundTool is one tool find_tools returns.
type foundTool struct {
	Tool  string `json:"tool"`
	About string `json:"about"`
}

// serviceSummary describes a service when a search finds nothing.
type serviceSummary struct {
	About  string   `json:"about,omitempty"`
	Tools  int      `json:"tools"`
	Groups []string `json:"groups"`
}

// findToolsCall runs one find_tools call.
func (r *run) findToolsCall(ctx context.Context, c models.ToolCall, arguments string) models.Message {
	var in struct {
		What    string `json:"what"`
		Service string `json:"service"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return toolError(c, err.Error())
	}
	if _, ok := r.spec.canConnect(in.Service); ok {
		return r.offerToConnect(ctx, c, []string{in.Service})
	}
	services := r.services()
	if in.Service != "" && !slices.ContainsFunc(services, func(s service) bool { return s.name == in.Service }) {
		names := make([]string, 0, len(services))
		for _, s := range services {
			names = append(names, s.name)
		}
		return toolError(c, fmt.Sprintf("there is no service %q; the services are: %s", in.Service, strings.Join(names, ", ")))
	}
	r.tellLooking(ctx, in.Service)
	var out struct {
		Found    []foundTool               `json:"found"`
		Connect  []canBeConnected          `json:"can_be_connected,omitempty"`
		Services map[string]serviceSummary `json:"services,omitempty"`
		Note     string                    `json:"note"`
	}
	out.Found = []foundTool{}
	if strings.TrimSpace(in.What) != "" {
		allow := func(name string) bool {
			return r.mayFind(name) && (in.Service == "" || r.spec.tools[name].server == in.Service)
		}
		var names []string
		if full, ok := r.toolNamed(strings.TrimSpace(in.What)); ok && allow(full) {
			names = append(names, full)
		}
		for _, h := range r.spec.search.Search(in.What, foundPerSearch, allow) {
			if len(names) < foundPerSearch && !slices.Contains(names, h.Name) {
				names = append(names, h.Name)
			}
		}
		if len(names) == 0 && in.Service != "" {
			names = r.smallService(in.Service)
		}
		for _, name := range names {
			r.foundTool(name)
			out.Found = append(out.Found, foundTool{Tool: name, About: firstLine(r.spec.tools[name].summary)})
		}
	}
	if len(out.Found) == 0 && strings.TrimSpace(in.What) == "" && in.Service != "" {
		for _, name := range r.smallService(in.Service) {
			r.foundTool(name)
			out.Found = append(out.Found, foundTool{Tool: name, About: firstLine(r.spec.tools[name].summary)})
		}
	}
	if len(out.Found) > 0 {
		var asked []string
		out.Note = "These tools are ready from your next step; call them as usual."
		if in.Service == "" {
			fits := r.alsoFits(in.What)
			asked = r.askedFor(in.What, fits)
			for _, name := range asked {
				if !slices.Contains(fits, name) {
					fits = append(fits, name)
				}
			}
			out.Connect = r.spec.describeConnectable(fits)
		}
		switch {
		case len(asked) > 0:
			r.tellToConnect(ctx, asked)
			out.Note += " " + strings.Join(asked, " and ") + " is not connected, and the person now sees a button to connect it. " +
				"If the task needs it, do not use another service in its place: tell them to connect it and ask again."
		case len(out.Connect) > 0:
			out.Note += " If none of them does it, a service in can_be_connected might: call find_tools with that service, " +
				"and the person is asked to connect it."
		}
		text, _ := json.Marshal(out)
		return toolOutput(c, string(text))
	}
	if in.Service == "" {
		if fits := r.onlyFits(in.What); len(fits) > 0 {
			return r.offerToConnect(ctx, c, fits)
		}
	}
	out.Services = map[string]serviceSummary{}
	for _, s := range services {
		if in.Service == "" || s.name == in.Service {
			out.Services[s.name] = serviceSummary{About: s.about, Tools: s.tools, Groups: r.spec.search.Topics(s.name, 12)}
		}
	}
	if strings.TrimSpace(in.What) == "" {
		out.Note = "Search with what, using the words of a group, to get its tools."
	} else {
		out.Note = "Nothing fitted those words. Try other words, the words of a group, or ask the person what they mean."
	}
	text, _ := json.Marshal(out)
	return toolOutput(c, string(text))
}

// smallService returns all the tools a service may give when it has no more than one search returns.
func (r *run) smallService(name string) []string {
	var names []string
	for _, def := range r.spec.defs {
		if r.spec.tools[def.Name].server == name && r.mayFind(def.Name) {
			names = append(names, def.Name)
		}
	}
	if len(names) > foundPerSearch {
		return nil
	}
	return names
}

// service is an MCP server or tool driver with held-back tools.
type service struct {
	name  string
	about string
	tools int
}

// services lists the agent's services with held-back tools.
func (r *run) services() []service {
	var out []service
	for _, def := range r.spec.defs {
		t := r.spec.tools[def.Name]
		if !t.heldBack() {
			continue
		}
		at := slices.IndexFunc(out, func(s service) bool { return s.name == t.server })
		if at < 0 {
			out = append(out, service{name: t.server, about: t.serverAbout})
			at = len(out) - 1
		}
		out[at].tools++
	}
	return out
}

// servicesNote lists the agent's services for the model; empty when no tools are held back.
func (r *run) servicesNote() string {
	if !r.spec.findTools {
		return ""
	}
	var b strings.Builder
	services := r.services()
	if len(services) > 0 || len(r.spec.signInLater) > 0 {
		b.WriteString("Your services. Some of their tools are loaded. Call only tools you have; to use another, first call " +
			"find_tools with what you want to do or with the tool's exact name:")
	}
	for _, s := range services {
		b.WriteString("\n- " + s.name + ": " + r.newNote(s.name))
		if s.about != "" {
			b.WriteString(strings.TrimSuffix(s.about, ".") + ". ")
		}
		fmt.Fprintf(&b, "%d tools", s.tools)
		if topics := r.spec.search.Topics(s.name, topicsPerService); len(topics) > 0 {
			b.WriteString(": " + strings.Join(topics, ", ") + ", …")
		}
		if names := r.spec.search.Examples(s.name, examplesPerService); len(names) > 0 {
			b.WriteString("; e.g. " + strings.Join(names, ", "))
		}
	}
	b.WriteString(r.laterNote())
	if len(r.spec.connectable) > 0 {
		b.WriteString("\nThe person can connect more services. When a task needs something your tools cannot do, call find_tools " +
			"with what you want to do before you say it is not possible.")
	}
	return strings.TrimSpace(b.String())
}

// foundTool loads a tool find_tools returned and notes it for the run log.
func (r *run) foundTool(name string) {
	r.thinkBeforeDeleting(name)
	r.load(name)
	if !slices.Contains(r.found, name) {
		r.found = append(r.found, name)
	}
}

// tellLooking tells the person once per service that the agent looks for a tool.
func (r *run) tellLooking(ctx context.Context, name string) {
	if r.looked[name] {
		return
	}
	if r.looked == nil {
		r.looked = map[string]bool{}
	}
	r.looked[name] = true
	message := "Looking for the right tool…"
	if name != "" {
		message = "Looking for the right tool in " + shown(name) + "…"
	}
	_ = r.emit(ctx, &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Progress{Progress: &agentosv1.Progress{
		Kind: agentosv1.ProgressKind_PROGRESS_KIND_LOOKING_FOR_TOOLS, RunId: r.id, ParentRunId: r.parentID,
		Tool: findToolsName, Service: name, Message: message,
	}}})
}

// shown writes a service's name the way a person would read it, e.g. "code-hub" as "Code hub".
func shown(name string) string {
	name = strings.TrimSpace(strings.NewReplacer("_", " ", "-", " ").Replace(name))
	if name == "" || strings.ToLower(name) != name {
		return name
	}
	return strings.ToUpper(name[:1]) + name[1:]
}

// firstLine returns the first line of a description, shortened.
func firstLine(text string) string {
	text, _, _ = strings.Cut(strings.TrimSpace(text), "\n")
	if len(text) > firstLineLimit {
		text = text[:firstLineLimit] + "…"
	}
	return text
}
