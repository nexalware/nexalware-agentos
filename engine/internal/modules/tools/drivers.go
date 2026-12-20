package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
)

// Limits on what a tool driver may describe.
const (
	maxDriverTools  = 256
	driverListTime  = 10 * time.Second
	driverStartWait = 20 * time.Second
	maxDriverResult = 100_000
)

// driverToolName matches a tool driver's own name for one of its tools.
var driverToolName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// DriverChoice is which tools of a tool driver an agent gets.
//
// Fields:
//
//	Name: The driver's name in nexalware.toml, e.g. "weather".
//	UseOnlyTheseTools, NeverUseTheseTools: The driver's own tool names.
//	AskBeforeUsing: These ask the approver before every call, on top of what the driver and the
//	  owner already make ask.
//	AlwaysShowTheseTools: Sent from the start.
//	About: What the driver is for.
type DriverChoice struct {
	Name                 string
	UseOnlyTheseTools    []string
	NeverUseTheseTools   []string
	AskBeforeUsing       []string
	AlwaysShowTheseTools []string
	About                string
}

// callIDKey carries a tool call's stable id in its context.
type callIDKey struct{}

// WithCallID returns a context whose tool call has this id, the same for every try of the call.
func WithCallID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, callIDKey{}, id)
}

// callID is the id of the call the context belongs to, or empty.
func callID(ctx context.Context) string {
	id, _ := ctx.Value(callIDKey{}).(string)
	return id
}

// DriverKinds returns "tool": tool drivers give agents tools written in any language.
func (m *Module) DriverKinds() []string {
	return []string{driverhost.KindTool}
}

// driver finds a running tool driver by its name in nexalware.toml.
func (m *Module) driver(name string) (*driverhost.Driver, error) {
	var drivers []*driverhost.Driver
	if loaded := m.drivers.Load(); loaded != nil {
		drivers = *loaded
	}
	var names []string
	for _, d := range drivers {
		if d.Name() == name {
			return d, nil
		}
		names = append(names, d.Name())
	}
	if len(names) == 0 {
		return nil, fmt.Errorf("there is no tool driver %q: nexalware.toml lists none. Add it there:\n\n"+
			"  [drivers.%s]\n  kind = \"tool\"\n  command = [\"<the program>\"]", name, name)
	}
	return nil, fmt.Errorf("there is no tool driver %q in nexalware.toml; its tool drivers are: %s", name, strings.Join(names, ", "))
}

// BuildDriver lists a tool driver's tools and makes the ones the agent gets for one run.
func (m *Module) BuildDriver(ctx context.Context, choice DriverChoice, s *Session) ([]Tool, error) {
	if err := choice.check(); err != nil {
		return nil, err
	}
	d, err := m.driver(choice.Name)
	if err != nil {
		return nil, err
	}
	conn := waitForDriver(ctx, d)
	if conn == nil {
		st := d.Status()
		return nil, fmt.Errorf("the tool driver %q is not running (%s). See why with: nexalware agentos engine logs", choice.Name,
			cmp.Or(st.Reason, string(st.State)))
	}
	client := driverv1.NewToolDriverServiceClient(conn)
	listCtx, cancel := context.WithTimeout(ctx, driverListTime)
	defer cancel()
	listed, err := client.ListTools(listCtx, &driverv1.ListToolsRequest{})
	if err != nil {
		return nil, fmt.Errorf("the tool driver %q could not list its tools: %s", choice.Name, status.Convert(err).Message())
	}
	user, _ := s.account()
	return driverTools(choice, listed.GetTools(), client, user)
}

// waitForDriver returns the driver's connection, waiting a little while it starts or restarts, as
// right after the engine starts; nil when it is not ready in time.
func waitForDriver(ctx context.Context, d *driverhost.Driver) grpc.ClientConnInterface {
	changes, stop := d.Watch()
	defer stop()
	limit := time.NewTimer(driverStartWait)
	defer limit.Stop()
	for {
		if conn := d.Conn(); conn != nil {
			return conn
		}
		if d.Status().State == driverhost.Failed {
			return nil
		}
		select {
		case <-changes:
		case <-limit.C:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// check says, in plain words, what is wrong with a choice of a driver's tools.
func (c DriverChoice) check() error {
	if !serverName.MatchString(c.Name) {
		return errors.New("a tool driver's name must be 1-64 letters, digits, - or _")
	}
	for _, list := range [][]string{c.UseOnlyTheseTools, c.NeverUseTheseTools, c.AskBeforeUsing, c.AlwaysShowTheseTools} {
		for i, name := range list {
			if strings.TrimSpace(name) == "" || slices.Contains(list[:i], name) {
				return fmt.Errorf("tool names must not be empty or repeated: %q", name)
			}
		}
	}
	for _, name := range c.UseOnlyTheseTools {
		if slices.Contains(c.NeverUseTheseTools, name) {
			return fmt.Errorf("%q is in both use_only_these_tools and never_use_these_tools", name)
		}
	}
	return nil
}

// driverTools checks what a driver listed and makes the tools the agent gets.
func driverTools(choice DriverChoice, listed []*driverv1.DriverTool, client driverv1.ToolDriverServiceClient, user string) ([]Tool, error) {
	if len(listed) > maxDriverTools {
		return nil, fmt.Errorf("the tool driver %q lists %d tools; at most %d are allowed", choice.Name, len(listed), maxDriverTools)
	}
	names := make([]string, 0, len(listed))
	for _, t := range listed {
		if err := checkDriverTool(t); err != nil {
			return nil, fmt.Errorf("the tool driver %q: %w", choice.Name, err)
		}
		if slices.Contains(names, t.GetName()) {
			return nil, fmt.Errorf("the tool driver %q lists two tools named %q", choice.Name, t.GetName())
		}
		names = append(names, t.GetName())
	}
	for _, list := range []struct {
		setting string
		names   []string
	}{{"use_only_these_tools", choice.UseOnlyTheseTools}, {"never_use_these_tools", choice.NeverUseTheseTools},
		{"ask_before_using", choice.AskBeforeUsing}, {"always_show_these_tools", choice.AlwaysShowTheseTools}} {
		for _, name := range list.names {
			if !slices.Contains(names, name) {
				return nil, fmt.Errorf("%s: the tool driver %q has no tool %q. Its tools are: %s", list.setting, choice.Name, name,
					clip(strings.Join(names, ", "), 1500))
			}
		}
	}
	taken := map[string]bool{}
	var out []Tool
	for _, t := range listed {
		if (len(choice.UseOnlyTheseTools) > 0 && !slices.Contains(choice.UseOnlyTheseTools, t.GetName())) ||
			slices.Contains(choice.NeverUseTheseTools, t.GetName()) {
			continue
		}
		schema := t.GetParametersJson()
		if strings.TrimSpace(schema) == "" {
			schema = `{"type":"object"}`
		}
		risk := RiskOnlyReads
		if t.GetChanges() {
			risk = RiskUnknown
		}
		asks := t.GetAsksFirst() || slices.Contains(choice.AskBeforeUsing, t.GetName())
		out = append(out, Tool{
			Name:        modelToolName(choice.Name, t.GetName(), taken),
			Description: clip(fmt.Sprintf("A tool of the %q tool driver: %s", choice.Name, t.GetDescription()), maxDescription),
			Parameters:  schema,
			Touches:     t.GetTouches(),
			Changes:     t.GetChanges(),
			AsksFirst:   asks,
			Asks:        fmt.Sprintf("use %s of the %s tool driver", t.GetName(), choice.Name),
			Timeout:     time.Duration(t.GetSecondsPerCall() * float64(time.Second)),
			Run:         driverRun(choice.Name, t.GetName(), client, user),
			Server:      choice.Name,
			Original:    t.GetName(),
			Summary:     t.GetDescription(),
			ServerAbout: choice.About,
			AlwaysShow:  slices.Contains(choice.AlwaysShowTheseTools, t.GetName()),
			Risk:        risk,
		})
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("the tool driver %q offers no tools the agent may use", choice.Name)
	}
	return out, nil
}

// checkDriverTool refuses a tool a driver described wrongly.
func checkDriverTool(t *driverv1.DriverTool) error {
	switch {
	case !driverToolName.MatchString(t.GetName()):
		return fmt.Errorf("the tool name %q must be 1-64 letters, digits, - or _", clip(t.GetName(), 80))
	case strings.TrimSpace(t.GetDescription()) == "":
		return fmt.Errorf("the tool %q has no description; the model needs one to know when to use it", t.GetName())
	case t.GetTouches() != "" && (!slices.Contains(Touches, t.GetTouches()) || t.GetTouches() == mcpTouch):
		return fmt.Errorf("the tool %q touches %q; use one of files, network, screen, clipboard, commands, money, messages, or nothing",
			t.GetName(), clip(t.GetTouches(), 40))
	case t.GetSecondsPerCall() < 0 || time.Duration(t.GetSecondsPerCall()*float64(time.Second)) > maxCallTime:
		return fmt.Errorf("the tool %q: seconds_per_call must be between 0 and %d", t.GetName(), int(maxCallTime.Seconds()))
	}
	if schema := strings.TrimSpace(t.GetParametersJson()); schema != "" {
		var object map[string]any
		if json.Unmarshal([]byte(schema), &object) != nil {
			return fmt.Errorf("the tool %q: parameters_json must be a JSON Schema object", t.GetName())
		}
	}
	return nil
}

// driverRun calls one tool of a driver; a call the driver says failed is an error the model can act on.
func driverRun(driver, tool string, client driverv1.ToolDriverServiceClient, user string) func(ctx context.Context, arguments json.RawMessage) (string, error) {
	return func(ctx context.Context, arguments json.RawMessage) (string, error) {
		got, err := client.CallTool(ctx, &driverv1.CallToolRequest{Tool: tool, ArgumentsJson: string(arguments), User: user, CallId: callID(ctx)})
		if err != nil {
			if status.Code(err) == codes.Unavailable {
				return "", fmt.Errorf("the tool driver %q stopped; the engine restarts it, so try again shortly", driver)
			}
			return "", fmt.Errorf("the tool driver %q could not run %s: %s", driver, tool, clip(status.Convert(err).Message(), 500))
		}
		text := clip(got.GetText(), maxDriverResult)
		if got.GetFailed() {
			return "", errors.New(cmp.Or(text, tool+" failed and gave no reason"))
		}
		return text, nil
	}
}
