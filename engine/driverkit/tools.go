package driverkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
)

// What a tool can touch, for the owner's rules in nexalware.toml; a tool that touches nothing
// leaves Touches empty.
const (
	TouchesFiles     = "files"
	TouchesNetwork   = "network"
	TouchesScreen    = "screen"
	TouchesClipboard = "clipboard"
	TouchesCommands  = "commands"
	TouchesMoney     = "money"
	TouchesMessages  = "messages"
)

// Tool is one tool a tool driver offers to agents.
//
// Fields:
//
//	Name: 1-64 letters, digits, - or _; the model sees it as <driver>__<name>.
//	Description: What it does and when to use it, for the model.
//	Parameters: The JSON Schema of its arguments, an object, e.g. {"type":"object","properties":{...}}.
//	  Empty means it takes no arguments. The engine checks every call's arguments against it.
//	Touches: What it can touch, one of the Touches constants; empty for nothing.
//	Changes: It changes something, such as sending a message, so each call is written to the
//	  engine's action log.
//	AsksFirst: It asks the person before every call.
//	Timeout: How long one call may take; 0 means the engine's usual limit, at most 15 minutes.
type Tool struct {
	Name        string
	Description string
	Parameters  string
	Touches     string
	Changes     bool
	AsksFirst   bool
	Timeout     time.Duration
}

// Call is one call of a tool.
//
// Fields:
//
//	Tool: The tool's name.
//	Arguments: The arguments, already checked against the tool's Parameters.
//	User: The user the agent works for, when the app named one; keep each user's data apart.
//	CallID: The same for every try of one call, so the tool can avoid doing it twice.
type Call struct {
	Tool      string
	Arguments json.RawMessage
	User      string
	CallID    string
}

// ToolDriver is what every tool driver implements: it lists its tools and runs them.
type ToolDriver interface {
	Tools(ctx context.Context) ([]Tool, error)
	Call(ctx context.Context, call Call) (string, error)
}

// ToolFailed is a call that did not work, with a reason the model reads and can act on.
type ToolFailed struct {
	Reason string
}

// Error returns the reason.
func (e *ToolFailed) Error() string {
	return e.Reason
}

// Failed reports a call that did not work, e.g. Failed("no city named %q", city); the model sees
// the reason. Any other error is shown to the model only as "the tool failed".
func Failed(format string, args ...any) error {
	return &ToolFailed{Reason: fmt.Sprintf(format, args...)}
}

// MainTools serves a tool driver and exits when the engine stops it; it is the whole of a tool
// driver's main.
func MainTools(info Info, d ToolDriver) {
	if err := ServeTools(context.Background(), info, d); err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
}

// ServeTools serves a tool driver on the engine's socket until the engine stops it.
func ServeTools(ctx context.Context, info Info, d ToolDriver) error {
	return onEngineSocket(ctx, func(ctx context.Context, listener net.Listener) error {
		return ServeToolsOn(ctx, listener, info, d)
	})
}

// ServeToolsOn answers the driver protocol for a tool driver on listener until ctx ends; tests use it
// with their own listener.
func ServeToolsOn(ctx context.Context, listener net.Listener, info Info, d ToolDriver) error {
	return serveKind(ctx, listener, &driverServer{info: info, kind: driverv1.Kind_KIND_TOOL, driver: d}, func(server *grpc.Server) {
		driverv1.RegisterToolDriverServiceServer(server, &toolServer{driver: d})
	})
}

// toolServer serves the tool calls, refusing tools the driver does not list.
type toolServer struct {
	driverv1.UnimplementedToolDriverServiceServer
	driver ToolDriver
}

// ListTools lists the driver's tools.
func (s *toolServer) ListTools(ctx context.Context, _ *driverv1.ListToolsRequest) (*driverv1.ListToolsResponse, error) {
	tools, err := s.driver.Tools(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "could not list the tools: %s", bounded(err.Error(), maxReason))
	}
	out := &driverv1.ListToolsResponse{}
	for _, t := range tools {
		out.Tools = append(out.Tools, &driverv1.DriverTool{Name: t.Name, Description: t.Description, ParametersJson: t.Parameters,
			Touches: t.Touches, Changes: t.Changes, AsksFirst: t.AsksFirst, SecondsPerCall: t.Timeout.Seconds()})
	}
	return out, nil
}

// CallTool runs one tool; a failure becomes a failed result the model reads.
func (s *toolServer) CallTool(ctx context.Context, req *driverv1.CallToolRequest) (*driverv1.CallToolResponse, error) {
	tools, err := s.driver.Tools(ctx)
	if err != nil {
		return nil, status.Errorf(codes.Unavailable, "could not list the tools: %s", bounded(err.Error(), maxReason))
	}
	known := false
	for _, t := range tools {
		known = known || t.Name == req.GetTool()
	}
	if !known {
		return nil, status.Errorf(codes.NotFound, "this driver has no tool %q", bounded(req.GetTool(), 128))
	}
	text, err := s.driver.Call(ctx, Call{Tool: req.GetTool(), Arguments: json.RawMessage(req.GetArgumentsJson()),
		User: req.GetUser(), CallID: req.GetCallId()})
	var failed *ToolFailed
	switch {
	case err == nil:
		return &driverv1.CallToolResponse{Text: text}, nil
	case ctx.Err() != nil:
		return nil, status.FromContextError(ctx.Err()).Err()
	case errors.As(err, &failed):
		return &driverv1.CallToolResponse{Text: failed.Reason, Failed: true}, nil
	}
	fmt.Fprintf(os.Stderr, "tool %s failed: %v\n", req.GetTool(), err)
	return &driverv1.CallToolResponse{Text: req.GetTool() + " failed", Failed: true}, nil
}
