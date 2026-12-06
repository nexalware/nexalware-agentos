package main

import (
	"bytes"
	"context"
	"errors"
	"net"
	"strings"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/termui"
)

// fakeEngine plays one agent run: it starts, starts a crew agent, asks for a tool, and answers.
type fakeEngine struct {
	agentosv1.UnimplementedEngineServer
	start      *agentosv1.StartRun
	toolResult *agentosv1.ToolResult
	down       bool
}

func (f *fakeEngine) RunAgent(stream grpc.BidiStreamingServer[agentosv1.AgentClientMessage, agentosv1.AgentEvent]) error {
	if f.down {
		return status.Error(codes.Unavailable, "no provider")
	}
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	f.start = first.GetStart()
	send := func(e *agentosv1.AgentEvent) { _ = stream.Send(e) }
	send(&agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Started{Started: &agentosv1.RunStarted{RunId: "run_1", Model: "groq/openai/gpt-oss-120b", CrewAgents: 4}}})
	send(&agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Progress{Progress: &agentosv1.Progress{
		Kind: agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_STARTED, Message: "Started a crew agent: prices in Lagos"}}})
	send(&agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_ToolCall{ToolCall: &agentosv1.ToolCallRequested{CallId: "c1", Tool: "search"}}})
	answer, err := stream.Recv()
	if err != nil {
		return err
	}
	f.toolResult = answer.GetToolResult()
	send(&agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Completed{Completed: &agentosv1.RunCompleted{
		RunId: "run_1", Text: "Rice costs more this month.\nBeans cost the same.", Steps: 3, ToolCalls: 2, CostUsd: 0.0031, CostKnown: true,
		CrewAgents: []*agentosv1.CrewAgentSummary{{RunId: "run_2"}}}}})
	return nil
}

func fakeClient(t *testing.T, f *fakeEngine) agentosv1.EngineClient {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	agentosv1.RegisterEngineServer(server, f)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///engine",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return agentosv1.NewEngineClient(conn)
}

func TestRunShowsTheWorkTheAnswerAndTheCost(t *testing.T) {
	f := &fakeEngine{}
	var screen bytes.Buffer
	start := &agentosv1.StartRun{Agent: &agentosv1.AgentSpec{Name: "assistant"}}
	if err := runAgent(t.Context(), termui.NewPlain(&screen), fakeClient(t, f), start); err != nil {
		t.Fatal(err)
	}
	text := screen.String()
	for _, want := range []string{
		"Running an agent on nexalware/agent",
		"✓  Using groq/openai/gpt-oss-120b  it can lead up to 4 crew agents at once",
		"✓  Started a crew agent: prices in Lagos",
		"Rice costs more this month.",
		"Beans cost the same.",
		"3 steps · 2 tool calls · 1 crew agent · $0.0031",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the screen does not say %q:\n%s", want, text)
		}
	}
	if f.start.GetAgent().GetName() != "assistant" || f.toolResult.GetError() == "" {
		t.Errorf("start = %v, tool result = %v", f.start, f.toolResult)
	}
}

func TestRunExplainsWhyItCouldNotFinish(t *testing.T) {
	var screen bytes.Buffer
	err := runAgent(t.Context(), termui.NewPlain(&screen), fakeClient(t, &fakeEngine{down: true}), &agentosv1.StartRun{})
	var shown shownError
	if !errors.As(err, &shown) {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(screen.String(), "x  The run did not finish") || !strings.Contains(screen.String(), "no provider") {
		t.Errorf("screen:\n%s", screen.String())
	}
}
