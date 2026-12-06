package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/termui"
)

// tryAgent runs nexalware agentos run: one agent, with no tools of its own, on a task from the terminal.
func tryAgent(args []string) error {
	flags := flag.NewFlagSet("run", flag.ExitOnError)
	model := flags.String("model", "nexalware/agent", "model or tier")
	instructions := flags.String("instructions", "", "what the agent is and how it should work")
	name := flags.String("name", "assistant", "the agent's name in logs and memory")
	thread := flags.String("thread", "", "remember the conversation under this thread id, so the next run can continue it")
	maxSteps := flags.Int("max-steps", 0, "most model calls; 0 for the engine default")
	maxCost := flags.Float64("max-cost", 0, "most US dollars the run may spend; 0 for no limit")
	timeout := flags.Duration("timeout", 0, "how long the run may take, e.g. 2m; 0 for the engine default")
	crewAgents := flags.Int("crew-agents", -1, "how many crew agents may work at once; -1 for the engine default, 0 for none")
	flags.IntVar(crewAgents, "helpers", -1, "the old name of -crew-agents")
	flags.Parse(args)
	if flags.NArg() != 1 || strings.TrimSpace(flags.Arg(0)) == "" {
		fail(usageText)
	}
	agent := &agentosv1.AgentSpec{Name: *name, Model: *model, Instructions: *instructions, Memory: *thread != "",
		Limits: &agentosv1.AgentLimits{}}
	if *maxSteps > 0 {
		agent.Limits.MaxSteps = ptr(int32(*maxSteps))
	}
	if *maxCost > 0 {
		agent.Limits.MaxCostUsd = maxCost
	}
	if *timeout > 0 {
		agent.Limits.TimeoutSeconds = ptr(timeout.Seconds())
	}
	if *crewAgents >= 0 {
		agent.CrewAgents = ptr(int32(*crewAgents))
	}
	start := &agentosv1.StartRun{
		Agent:  agent,
		Input:  &agentosv1.Message{Role: agentosv1.Role_ROLE_USER, Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: flags.Arg(0)}}}},
		Labels: &agentosv1.CallLabels{Thread: *thread, Agent: *name},
		Folder: here(),
	}

	client, ctx, closeConn, err := connect(engineAddress())
	if err != nil {
		return err
	}
	defer closeConn()
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt)
	defer stop()
	return runAgent(ctx, termui.New(true), client, start)
}

// ptr returns a pointer to v.
func ptr[T any](v T) *T {
	return &v
}

// runAgent runs one agent and shows, in plain words, what it does, its answer and what it cost.
func runAgent(ctx context.Context, ui *termui.UI, client agentosv1.EngineClient, start *agentosv1.StartRun) error {
	ui.Intro("Running an agent on " + modelOrDefault(start.GetAgent().GetModel()))
	stream, err := client.RunAgent(ctx)
	if err == nil {
		err = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Start{Start: start}})
	}
	if err != nil {
		return ended(ui, nil, err)
	}
	began := time.Now()
	spin := ui.Spin("Working…")
	for {
		event, err := stream.Recv()
		if err != nil {
			if errors.Is(err, io.EOF) {
				err = errors.New("the engine ended the run without an answer")
			}
			return ended(ui, spin, err)
		}
		switch e := event.GetEvent().(type) {
		case *agentosv1.AgentEvent_Started:
			note := "it works alone"
			if n := e.Started.GetCrewAgents(); n > 0 {
				note = fmt.Sprintf("it can lead up to %d crew agents at once", n)
			}
			spin.Done("Using "+e.Started.GetModel(), note)
			if advice := e.Started.GetAdvice(); advice != "" {
				ui.Warn(advice)
			}
			spin = ui.Spin("Working…")
		case *agentosv1.AgentEvent_Progress:
			spin = progressed(ui, spin, e.Progress)
		case *agentosv1.AgentEvent_ToolCall:
			_ = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_ToolResult{ToolResult: &agentosv1.ToolResult{
				CallId: e.ToolCall.GetCallId(), Result: &agentosv1.ToolResult_Error{Error: "this tool is not available from the terminal"}}}})
		case *agentosv1.AgentEvent_Approval:
			_ = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Approval{Approval: &agentosv1.ApprovalDecision{
				ApprovalId: e.Approval.GetApprovalId(), Approved: false, Reason: "approvals are not available from the terminal"}}})
		case *agentosv1.AgentEvent_Completed:
			spin.Done("Finished", "")
			showAnswer(ui, e.Completed, time.Since(began))
			return nil
		}
	}
}

// progressed shows one progress event and starts a new spinner for the work that follows.
func progressed(ui *termui.UI, spin *termui.Spinner, p *agentosv1.Progress) *termui.Spinner {
	text := p.GetMessage()
	if text == "" {
		return spin
	}
	switch p.GetKind() {
	case agentosv1.ProgressKind_PROGRESS_KIND_CREW_AGENT_FAILED, agentosv1.ProgressKind_PROGRESS_KIND_MESSAGE_REFUSED:
		spin.Fail(text)
	default:
		spin.Done(text, "")
	}
	return ui.Spin("Working…")
}

// showAnswer shows the agent's answer and a one-line account of the run.
func showAnswer(ui *termui.UI, done *agentosv1.RunCompleted, took time.Duration) {
	if done.GetIncomplete() {
		ui.Warn("The agent stopped at a limit before it finished; this is what it had so far.")
	}
	ui.Section("Answer")
	for _, line := range strings.Split(strings.TrimSpace(done.GetText()), "\n") {
		ui.Line(line)
	}
	parts := []string{fmt.Sprintf("%.1fs", took.Seconds()), plural(int(done.GetSteps()), "step"),
		plural(int(done.GetToolCalls()), "tool call")}
	if n := len(done.GetCrewAgents()); n > 0 {
		parts = append(parts, plural(n, "crew agent"))
	}
	switch {
	case done.GetCostKnown() && done.GetCostUsd() == 0:
		parts = append(parts, "free")
	case done.GetCostKnown():
		parts = append(parts, fmt.Sprintf("$%.4f", done.GetCostUsd()))
	default:
		parts = append(parts, "cost unknown for some models")
	}
	ui.Outro(ui.Dim(strings.Join(parts, " · ")))
}

// ended shows why a run could not finish and returns the error for the exit code.
func ended(ui *termui.UI, spin *termui.Spinner, err error) error {
	text := "The run did not finish"
	if spin != nil {
		spin.Fail(text)
	} else {
		ui.Fail(text)
	}
	message := describe(err)
	if status.Code(err) == codes.Canceled {
		message = "You stopped it."
	}
	ui.Line(ui.Dim(message))
	ui.Outro(ui.Dim("Details are in the engine log: ") + ui.Accent("nexalware agentos engine logs"))
	return shownError{errors.New(message)}
}

// modelOrDefault names the model a spec uses.
func modelOrDefault(model string) string {
	if model == "" {
		return "nexalware/agent"
	}
	return model
}

// plural writes "1 step" or "3 steps".
func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}

// here is the folder the command runs in, where an agent starts; empty when it cannot be told.
func here() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}
