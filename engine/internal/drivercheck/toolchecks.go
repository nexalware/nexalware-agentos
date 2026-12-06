package drivercheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"google.golang.org/grpc/codes"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
)

var toolNamePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// toolTouches are what a tool may say it touches.
var toolTouches = []string{"", "files", "network", "screen", "clipboard", "commands", "money", "messages"}

// toolChecks are the checks for tool drivers, after the handshake and health checks.
var toolChecks = []check{
	{"tools/list", checkToolList},
	{"tools/call", checkToolCall},
	{"tools/unknown-tool", checkUnknownTool},
}

// checkToolList requires at least one tool, each described so the engine will offer it.
func checkToolList(ctx context.Context, s *session) error {
	res, err := driverv1.NewToolDriverServiceClient(s.conn).ListTools(ctx, &driverv1.ListToolsRequest{})
	if err != nil {
		return fmt.Errorf("ListTools failed: %v", err)
	}
	if len(res.GetTools()) == 0 {
		return errors.New("the driver lists no tools")
	}
	var seen []string
	for _, t := range res.GetTools() {
		name := t.GetName()
		switch {
		case !toolNamePattern.MatchString(name):
			return fmt.Errorf("tool name %q must be 1-64 letters, digits, - or _", name)
		case slices.Contains(seen, name):
			return fmt.Errorf("two tools are named %q", name)
		case strings.TrimSpace(t.GetDescription()) == "":
			return fmt.Errorf("tool %q has no description; the model needs one to know when to use it", name)
		case !slices.Contains(toolTouches, t.GetTouches()):
			return fmt.Errorf("tool %q touches %q; use one of files, network, screen, clipboard, commands, money, messages, or nothing", name, t.GetTouches())
		case t.GetSecondsPerCall() < 0 || t.GetSecondsPerCall() > 900:
			return fmt.Errorf("tool %q: seconds_per_call must be between 0 and 900", name)
		}
		if schema := strings.TrimSpace(t.GetParametersJson()); schema != "" {
			var object map[string]any
			if json.Unmarshal([]byte(schema), &object) != nil {
				return fmt.Errorf("tool %q: parameters_json must be a JSON Schema object", name)
			}
		}
		seen = append(seen, name)
	}
	s.tools = res.GetTools()
	return nil
}

// checkToolCall calls the first tool that changes nothing and touches nothing, with no arguments: it
// must answer, with a result or a failure, rather than crash. Tools that change things are never
// called, so checking a driver sends no messages and spends no money.
func checkToolCall(ctx context.Context, s *session) error {
	i := slices.IndexFunc(s.tools, func(t *driverv1.DriverTool) bool { return !t.GetChanges() && t.GetTouches() == "" })
	if i < 0 {
		return skipError{"every tool changes or touches something, so none is called"}
	}
	name := s.tools[i].GetName()
	_, err := driverv1.NewToolDriverServiceClient(s.conn).CallTool(ctx, &driverv1.CallToolRequest{Tool: name, ArgumentsJson: "{}",
		User: "driver-test", CallId: "driver-test-1"})
	if err != nil {
		return fmt.Errorf("calling %q with no arguments failed with %v; answer with a failed result (failed=true) whose text says what is missing", name, err)
	}
	return nil
}

// checkUnknownTool requires a tool the driver does not list to be refused as not found.
func checkUnknownTool(ctx context.Context, s *session) error {
	_, err := driverv1.NewToolDriverServiceClient(s.conn).CallTool(ctx, &driverv1.CallToolRequest{Tool: "no-such-tool-driver-test", ArgumentsJson: "{}"})
	if codeOf(err) != codes.NotFound {
		return fmt.Errorf("calling a tool the driver does not list gave %v; it must answer NotFound", err)
	}
	return nil
}
