// Package agents runs agents: a model that calls tools in a loop until it can answer.
package agents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/santhosh-tekuri/jsonschema/v6"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/tidy"
	"github.com/nexalware/nexalware-agentos/engine/internal/toolsearch"
)

// Defaults and bounds of a run, from ADR 0004.
const (
	defaultModel           = models.AgentAlias
	defaultCrewAgents      = 4
	defaultApprovalTimeout = 300 * time.Second
	maxApprovalTimeout     = time.Hour
	maxCrewAgents          = 16
	defaultMaxSteps        = 8
	maxMaxSteps            = 1000
	defaultTimeout         = 120 * time.Second
	computerMaxSteps       = 50
	computerTimeout        = 30 * time.Minute
	maxTimeout             = 24 * time.Hour
	maxToolsPerAgent       = 64
	maxToolCallsPerStep    = 8
	maxInstructions        = 64 << 10
	maxDescription         = 2 << 10
	maxSchemaBytes         = 64 << 10
	maxResultBytes         = 256 << 10
	maxDepth               = 3
)

// taskSchema is the argument of every agent used as a tool.
const taskSchema = `{"type":"object","properties":{"task":{"type":"string","minLength":1,"description":"The whole task, with every detail the agent needs: it sees nothing else of this conversation."}},"required":["task"],"additionalProperties":false}`

var namePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// maxApprovalsPerRun is how many approvals one run may ask for; a variable so tests can lower it.
var maxApprovalsPerRun = 10

// toolTimeout is how long one tool call may take; a variable so tests can shorten it.
var toolTimeout = 30 * time.Second

// spec is a validated agent spec.
//
// Fields:
//
//	maxCost: 0 means no cost limit.
//	findTools: Tools are found when needed.
//	search: Search over held-back tools.
//	signInLater: Servers that need a sign-in, asked for when the model needs them.
//	lists: Each service's tool list by its fingerprint, for the most-used tools.
//	connectable: Services the person could connect.
//	offers: Search over held-back tools and connectable services.
//	shortenOld: Old tool results of long conversations are sent short.
//	onComputer: It has a built-in tool that uses this computer.
type spec struct {
	name            string
	model           string
	instructions    string
	maxSteps        int
	timeout         time.Duration
	maxCost         float64
	memory          bool
	approvalTimeout time.Duration
	crewAgents      int
	tools           map[string]tool
	defs            []models.ToolDef
	findTools       bool
	search          *toolsearch.Index
	signInLater     []laterService
	lists           map[string]string
	connectable     []connectable
	offers          *toolsearch.Index
	shortenOld      bool
	onComputer      bool
}

// laterService is an MCP server that needs a sign-in, kept until the model needs it.
type laterService struct {
	name     string
	about    string
	server   tools.MCPServer
	need     *tools.SignInNeeded
	approval bool
	box      *tools.Module
	policy   tools.Policy
}

// tool is one validated function tool.
//
// Fields:
//
//	approval: Ask the approver before every call.
//	asking: What the person is asked to allow, in plain words, when nothing more precise is known.
//	effects: Effect names; a tool with effects or approval is sensitive.
//	agent: For an agent used as a tool, its spec; nil for a function tool.
//	amount: The argument holding the amount; "" when the tool has none.
//	maxAmount, maxTotal: Limits per call and per run; nil means none.
//	server: Its MCP server or driver; empty for others.
//	original, summary: Its own name and description there.
//	alwaysShow: Sent from the start.
//	title, risk: Its readable name there, and what its server says it can do.
type tool struct {
	def       models.ToolDef
	schema    *jsonschema.Schema
	approval  bool
	effects   []string
	amount    string
	maxAmount *float64
	maxTotal  *float64
	agent     *spec
	touches   []string
	asking    string
	needs     func(arguments json.RawMessage) ([]tools.Need, error)
	timeout   time.Duration
	run       func(ctx context.Context, arguments json.RawMessage) (string, error)

	server      string
	original    string
	summary     string
	serverAbout string
	alwaysShow  bool
	title       string
	risk        tools.Risk
}

// sensitive reports whether each call is recorded in the action log.
func (t tool) sensitive() bool {
	return t.approval || len(t.effects) > 0
}

// money reports whether the tool can move money.
func (t tool) money() bool {
	return slices.Contains(t.effects, "money")
}

// parseSpec validates an agent spec from the protocol, with the agents it uses as tools, for a run
// on this computer; every agent in the tree needs its own name, so each tool call can be traced to
// the agent that made it.
func parseSpec(ctx context.Context, a *agentosv1.AgentSpec, box *tools.Module, session *tools.Session) (spec, error) {
	if box == nil {
		box = tools.NewModule()
	}
	s, err := parseSpecAt(ctx, a, 1, box, box.Policy(), session)
	if err != nil {
		return spec{}, err
	}
	seen := map[string]bool{}
	var walk func(spec) error
	walk = func(sp spec) error {
		if seen[sp.name] {
			return bad("two agents in this run are named %q; give each agent its own name", sp.name)
		}
		seen[sp.name] = true
		for _, t := range sp.tools {
			if t.agent != nil {
				if err := walk(*t.agent); err != nil {
					return err
				}
			}
		}
		return nil
	}
	if err := walk(s); err != nil {
		return spec{}, err
	}
	return s, nil
}

// parseSpecAt validates one agent of the tree under the owner's rules; depth 1 is the run's own agent.
func parseSpecAt(ctx context.Context, a *agentosv1.AgentSpec, depth int, box *tools.Module, policy tools.Policy, session *tools.Session) (spec, error) {
	if a == nil {
		return spec{}, bad("agent is required")
	}
	s := spec{
		name:            a.GetName(),
		model:           a.GetModel(),
		instructions:    a.GetInstructions(),
		memory:          a.GetMemory(),
		shortenOld:      a.ShortenOldResults == nil || a.GetShortenOldResults(),
		maxSteps:        defaultMaxSteps,
		timeout:         defaultTimeout,
		crewAgents:      defaultCrewAgents,
		approvalTimeout: defaultApprovalTimeout,
		tools:           map[string]tool{},
	}
	if !namePattern.MatchString(s.name) {
		return spec{}, bad("agent name must be 1-64 letters, digits, - or _")
	}
	if s.model == "" {
		s.model = defaultModel
	}
	if len(s.instructions) > maxInstructions {
		return spec{}, bad("instructions must be at most %d bytes", maxInstructions)
	}
	if a.CrewAgents != nil {
		if a.GetCrewAgents() < 0 || a.GetCrewAgents() > maxCrewAgents {
			return spec{}, bad("crew_agents must be between 0 and %d", maxCrewAgents)
		}
		s.crewAgents = int(a.GetCrewAgents())
	}
	if err := s.applyLimits(a.GetLimits()); err != nil {
		return spec{}, err
	}
	if len(a.GetTools()) > maxToolsPerAgent {
		return spec{}, bad("an agent may have at most %d tools", maxToolsPerAgent)
	}
	later := depth == 1 && (a.GetFindTools() == agentosv1.FindTools_FIND_TOOLS_ALWAYS ||
		a.GetFindTools() == agentosv1.FindTools_FIND_TOOLS_UNSPECIFIED)
	for i, t := range a.GetTools() {
		var parsed []tool
		var err error
		switch {
		case t.GetBuiltin() != nil:
			parsed, err = parseBuiltin(t, box, session)
			s.onComputer = s.onComputer || !slices.Contains(onlineTools, t.GetBuiltin().GetName())
		case t.GetMcp() != nil:
			var need *tools.SignInNeeded
			parsed, need, err = parseMCP(ctx, t, box, session, later)
			if need != nil {
				s.signInLater = append(s.signInLater, laterService{name: t.GetName(), about: t.GetMcp().GetAbout(),
					server: need.Server, need: need, approval: t.GetRequiresApproval(), box: box, policy: policy})
				continue
			}
		case t.GetDriver() != nil:
			parsed, err = parseDriver(ctx, t, box, session)
		default:
			var one tool
			one, err = parseTool(ctx, t, depth, box, policy, session)
			parsed = []tool{one}
		}
		if setup := (*tools.SetupProblem)(nil); errors.As(err, &setup) {
			return spec{}, &models.Error{Code: models.CodeInvalidRequest, Message: setup.ForPerson,
				ForDeveloper: fmt.Sprintf("tools[%d]: %s", i, setup.Details)}
		}
		if err != nil {
			return spec{}, bad("tools[%d]: %s", i, err.Error())
		}
		for _, p := range parsed {
			if err := p.obey(policy); err != nil {
				return spec{}, bad("tools[%d]: %s", i, err.Error())
			}
			if other, taken := s.tools[p.def.Name]; taken {
				if t.GetBuiltin() != nil && other.run != nil {
					continue
				}
				return spec{}, bad("tools[%d]: another tool is already named %q", i, p.def.Name)
			}
			s.tools[p.def.Name] = p
			s.defs = append(s.defs, p.def)
		}
	}
	if err := s.parseConnectable(a); err != nil {
		return spec{}, err
	}
	if err := s.decideFindTools(a.GetFindTools()); err != nil {
		return spec{}, err
	}
	if s.usesComputer() {
		limits := a.GetLimits()
		if limits.GetMaxSteps() == 0 {
			s.maxSteps = computerMaxSteps
		}
		if limits.GetTimeoutSeconds() == 0 {
			s.timeout = computerTimeout
		}
	}
	return s, nil
}

// usesComputer reports whether the agent can run commands or change files, which takes more steps
// and time than answering.
func (s spec) usesComputer() bool {
	for _, t := range s.tools {
		if t.needs != nil {
			return true
		}
	}
	return false
}

// parseBuiltin makes the tools of one built-in, such as files, from the engine's toolbox.
func parseBuiltin(t *agentosv1.ToolSpec, box *tools.Module, session *tools.Session) ([]tool, error) {
	b := t.GetBuiltin()
	if len(t.GetEffects()) > 0 || t.GetLimits() != nil {
		return nil, fmt.Errorf("built-in %q already knows what it touches; effects and limits cannot be set on it", b.GetName())
	}
	made, err := box.Build(b.GetName(), b.GetSettingsJson(), session)
	if err != nil {
		return nil, err
	}
	return fromToolbox(made, t.GetRequiresApproval())
}

// parseMCP connects to an MCP server and makes its tools for this run; with later, a needed sign-in is returned, not asked.
func parseMCP(ctx context.Context, t *agentosv1.ToolSpec, box *tools.Module, session *tools.Session, later bool) ([]tool, *tools.SignInNeeded, error) {
	m := t.GetMcp()
	switch {
	case !namePattern.MatchString(t.GetName()):
		return nil, nil, errors.New("an MCP server's name must be 1-64 letters, digits, - or _")
	case len(t.GetEffects()) > 0 || t.GetLimits() != nil || t.GetParametersJson() != "":
		return nil, nil, fmt.Errorf("MCP server %q: effects, limits and parameters come from the server and cannot be set", t.GetName())
	}
	server := tools.MCPServerFrom(t.GetName(), m)
	if later {
		made, need, err := box.BuildMCPOrNeedSignIn(ctx, server, session)
		if need != nil || err != nil {
			return nil, need, err
		}
		parsed, err := fromToolbox(made, t.GetRequiresApproval())
		return parsed, nil, err
	}
	made, err := box.BuildMCP(ctx, server, session)
	if err != nil {
		return nil, nil, err
	}
	parsed, err := fromToolbox(made, t.GetRequiresApproval())
	return parsed, nil, err
}

// parseDriver lists a tool driver's tools and makes the ones the agent gets for this run.
func parseDriver(ctx context.Context, t *agentosv1.ToolSpec, box *tools.Module, session *tools.Session) ([]tool, error) {
	d := t.GetDriver()
	switch {
	case !namePattern.MatchString(t.GetName()):
		return nil, errors.New("a tool driver's name must be 1-64 letters, digits, - or _")
	case len(t.GetEffects()) > 0 || t.GetLimits() != nil || t.GetParametersJson() != "":
		return nil, fmt.Errorf("tool driver %q: effects, limits and parameters come from the driver and cannot be set", t.GetName())
	}
	made, err := box.BuildDriver(ctx, tools.DriverChoice{Name: t.GetName(), UseOnlyTheseTools: d.GetUseOnlyTheseTools(),
		NeverUseTheseTools: d.GetNeverUseTheseTools(), AskBeforeUsing: d.GetAskBeforeUsing(),
		AlwaysShowTheseTools: d.GetAlwaysShowTheseTools(), About: d.GetAbout()}, session)
	if err != nil {
		return nil, err
	}
	return fromToolbox(made, t.GetRequiresApproval())
}

// fromToolbox turns tools the engine runs, built-in or from an MCP server, into the agent's tools.
func fromToolbox(made []tools.Tool, requiresApproval bool) ([]tool, error) {
	parsed := make([]tool, 0, len(made))
	for _, bt := range made {
		schema, raw, err := compileSchema(bt.Parameters)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", bt.Name, err)
		}
		p := tool{
			def:      models.ToolDef{Name: bt.Name, Description: bt.Description, Parameters: raw},
			schema:   schema,
			approval: bt.AsksFirst || requiresApproval,
			asking:   bt.Asks,
			needs:    bt.Needs,
			timeout:  bt.Timeout,
			run:      bt.Run,

			server:      bt.Server,
			original:    bt.Original,
			summary:     bt.Summary,
			serverAbout: bt.ServerAbout,
			alwaysShow:  bt.AlwaysShow,
			title:       bt.Title,
			risk:        bt.Risk,
		}
		if bt.Touches != "" {
			p.touches = []string{bt.Touches}
			if bt.Changes {
				p.effects = []string{bt.Touches}
			}
		}
		parsed = append(parsed, p)
	}
	return parsed, nil
}

// obey applies the owner's rules: a tool touching what the owner never allows is refused, and one
// touching what the owner wants asked about asks first.
func (t *tool) obey(policy tools.Policy) error {
	touches := t.touches
	if touches == nil {
		touches = t.effects
	}
	if what := policy.Refused(touches); what != "" {
		return fmt.Errorf("%q touches %s, which the owner does not allow (tools.permissions.never in nexalware.toml)", t.def.Name, what)
	}
	if policy.AsksFirst(touches) {
		t.approval = true
	}
	return nil
}

// sensitive reports whether any of the agent's tools, or of the agents it uses, records actions.
func (s spec) sensitive() bool {
	for _, t := range s.tools {
		if t.sensitive() || t.needs != nil || (t.agent != nil && t.agent.sensitive()) {
			return true
		}
	}
	return false
}

// applyLimits checks the caller's limits and keeps the defaults for unset ones.
func (s *spec) applyLimits(l *agentosv1.AgentLimits) error {
	if l == nil {
		return nil
	}
	if l.MaxSteps != nil {
		if l.GetMaxSteps() < 1 || l.GetMaxSteps() > maxMaxSteps {
			return bad("max_steps must be between 1 and %d", maxMaxSteps)
		}
		s.maxSteps = int(l.GetMaxSteps())
	}
	if l.TimeoutSeconds != nil {
		timeout := time.Duration(l.GetTimeoutSeconds() * float64(time.Second))
		if timeout < time.Second || timeout > maxTimeout {
			return bad("timeout_seconds must be between 1 and %d", int(maxTimeout.Seconds()))
		}
		s.timeout = timeout
	}
	if l.MaxCostUsd != nil {
		if l.GetMaxCostUsd() <= 0 {
			return bad("max_cost_usd must be positive")
		}
		s.maxCost = l.GetMaxCostUsd()
	}
	if l.ApprovalTimeoutSeconds != nil {
		wait := time.Duration(l.GetApprovalTimeoutSeconds()) * time.Second
		if wait < time.Second || wait > maxApprovalTimeout {
			return bad("approval_timeout_seconds must be between 1 and %d", int(maxApprovalTimeout.Seconds()))
		}
		s.approvalTimeout = wait
	}
	return nil
}

// parseTool validates one tool: a function in the SDK, or another agent.
func parseTool(ctx context.Context, t *agentosv1.ToolSpec, depth int, box *tools.Module, policy tools.Policy, session *tools.Session) (tool, error) {
	switch {
	case !namePattern.MatchString(t.GetName()):
		return tool{}, errors.New("name must be 1-64 letters, digits, - or _")
	case reserved(t.GetName()):
		return tool{}, fmt.Errorf("%q is the name of a built-in tool for crew agents; choose another name", t.GetName())
	case t.GetDescription() == "" || len(t.GetDescription()) > maxDescription:
		return tool{}, fmt.Errorf("description is required and must be at most %d bytes", maxDescription)
	case t.GetAgent() != nil:
		return parseAgentTool(ctx, t, depth, box, policy, session)
	case t.GetFunction() == nil:
		return tool{}, errors.New("a tool must be a function, an agent or a built-in")
	}
	schema, raw, err := compileSchema(t.GetParametersJson())
	if err != nil {
		return tool{}, fmt.Errorf("parameters_json: %w", err)
	}
	parsed := tool{
		def:      models.ToolDef{Name: t.GetName(), Description: t.GetDescription(), Parameters: raw},
		schema:   schema,
		approval: t.GetRequiresApproval(),
	}
	for _, e := range t.GetEffects() {
		name := actions.EffectName(e)
		if name == "" {
			return tool{}, fmt.Errorf("unknown effect %v", e)
		}
		if !slices.Contains(parsed.effects, name) {
			parsed.effects = append(parsed.effects, name)
		}
	}
	if parsed.money() && !parsed.approval {
		return tool{}, errors.New("a tool with the money effect must require approval")
	}
	if err := parsed.applyLimits(t.GetLimits(), raw); err != nil {
		return tool{}, err
	}
	return parsed, nil
}

// parseAgentTool validates an agent used as a tool: it starts fresh with only its task, so it has no
// memory, and approvals and limits belong on its own tools.
func parseAgentTool(ctx context.Context, t *agentosv1.ToolSpec, depth int, box *tools.Module, policy tools.Policy, session *tools.Session) (tool, error) {
	switch {
	case depth >= maxDepth:
		return tool{}, fmt.Errorf("agents used as tools can be nested at most %d levels deep", maxDepth)
	case t.GetRequiresApproval() || len(t.GetEffects()) > 0 || t.GetLimits() != nil:
		return tool{}, errors.New("an agent used as a tool cannot require approval or have effects or limits; put them on its own tools")
	case t.GetAgent().GetMemory():
		return tool{}, errors.New("an agent used as a tool starts fresh with only its task, so it cannot have memory")
	}
	child, err := parseSpecAt(ctx, t.GetAgent(), depth+1, box, policy, session)
	if err != nil {
		return tool{}, fmt.Errorf("agent %q: %w", t.GetAgent().GetName(), err)
	}
	schema, raw, err := compileSchema(taskSchema)
	if err != nil {
		return tool{}, err
	}
	return tool{
		def:    models.ToolDef{Name: t.GetName(), Description: t.GetDescription(), Parameters: raw},
		schema: schema,
		agent:  &child,
	}, nil
}

// applyLimits checks a tool's amount limits; the amount must be a required number argument.
func (t *tool) applyLimits(l *agentosv1.ToolLimits, raw json.RawMessage) error {
	if l == nil {
		return nil
	}
	if (l.MaxAmount != nil || l.MaxTotal != nil) && l.GetAmountArgument() == "" {
		return errors.New("max_amount and max_total need amount_argument")
	}
	if l.GetAmountArgument() == "" {
		return nil
	}
	if !t.sensitive() {
		return errors.New("amount limits are for sensitive tools; add effects or require approval")
	}
	var schema struct {
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(raw, &schema); err != nil {
		return errors.New("parameters_json cannot be read")
	}
	property, ok := schema.Properties[l.GetAmountArgument()]
	if !ok || (property.Type != "number" && property.Type != "integer") || !slices.Contains(schema.Required, l.GetAmountArgument()) {
		return fmt.Errorf("amount_argument %q must be a required argument of type number or integer", l.GetAmountArgument())
	}
	for _, limit := range []*float64{l.MaxAmount, l.MaxTotal} {
		if limit != nil && *limit <= 0 {
			return errors.New("max_amount and max_total must be positive")
		}
	}
	t.amount, t.maxAmount, t.maxTotal = l.GetAmountArgument(), l.MaxAmount, l.MaxTotal
	return nil
}

// compileSchema checks that a JSON Schema describes an object and compiles it, loading nothing.
func compileSchema(text string) (*jsonschema.Schema, json.RawMessage, error) {
	if text == "" {
		text = `{"type":"object","properties":{}}`
	}
	if len(text) > maxSchemaBytes {
		return nil, nil, fmt.Errorf("must be at most %d bytes", maxSchemaBytes)
	}
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(text)))
	if err != nil {
		return nil, nil, errors.New("must be valid JSON")
	}
	if obj, ok := doc.(map[string]any); !ok || obj["type"] != "object" {
		return nil, nil, errors.New(`must be a schema with "type": "object"`)
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(noLoader{})
	if err := c.AddResource(schemaURL, doc); err != nil {
		return nil, nil, errors.New("is not a valid schema")
	}
	schema, err := c.Compile(schemaURL)
	if err != nil {
		return nil, nil, errors.New("is not a valid schema; references to other files or URLs are not allowed")
	}
	return schema, json.RawMessage(text), nil
}

// schemaURL names every tool schema, so errors never show the engine's own folder.
const schemaURL = "urn:nexalware:tool"

// noLoader refuses every external schema, so a tool schema cannot read files or the network.
type noLoader struct{}

// Load always fails.
func (noLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("loading %s is not allowed", url)
}

// checkArguments parses a model's arguments and checks them against the tool's schema.
func (t tool) checkArguments(arguments string) (string, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader([]byte(arguments)))
	if err != nil {
		return "", errors.New("the arguments are not valid JSON")
	}
	if err := t.schema.Validate(doc); err != nil {
		var invalid *jsonschema.ValidationError
		if errors.As(err, &invalid) {
			return "", fmt.Errorf("the arguments do not match the tool's schema: %s", shortValidation(invalid))
		}
		return "", errors.New("the arguments do not match the tool's schema")
	}
	return arguments, nil
}

// shortValidation keeps the first lines of a validation error, enough for the model to fix its call.
func shortValidation(err *jsonschema.ValidationError) string {
	text := err.Error()
	if first, rest, ok := strings.Cut(text, "\n"); ok && strings.HasPrefix(first, "jsonschema validation failed") {
		text = strings.TrimSpace(rest)
	}
	return tidy.Cut(text, 500)
}

// bad returns an invalid_request error.
func bad(format string, args ...any) error {
	return models.Fail(models.CodeInvalidRequest, format, args...)
}
