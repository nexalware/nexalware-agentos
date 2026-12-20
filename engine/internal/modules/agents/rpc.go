package agents

import (
	"context"
	"errors"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/transport"
)

// sendGrace is how long a finished run waits for a client that stopped reading.
const sendGrace = 10 * time.Second

// rpc serves RunAgent.
type rpc struct {
	agentosv1.UnimplementedEngineServer
	module *Module
}

// RunAgent runs one agent: the handler runs the loop, one goroutine reads and one sends, so a slow client
// only ever holds up its own run.
func (s *rpc) RunAgent(stream grpc.BidiStreamingServer[agentosv1.AgentClientMessage, agentosv1.AgentEvent]) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	start := first.GetStart()
	if start == nil {
		return models.ToStatus(bad("the first message must be start"))
	}
	box := s.module.toolbox
	if box == nil {
		box = tools.NewModule()
	}
	session, err := box.Open(start.GetFolder(), start.GetAgent().GetName())
	if err != nil {
		return models.ToStatus(bad("%s", err.Error()))
	}
	defer session.Close()
	session.SetUser(start.GetLabels().GetUser(), start.GetUserSecrets())
	session.JoinConversation(start.GetLabels().GetUser(), start.GetLabels().GetThread())
	session.SetSignIn(func(a tools.SignInAsk) error {
		return stream.Send(&agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_SignInRequired{SignInRequired: tools.SignInEvent(a)}})
	})
	sp, err := parseSpec(stream.Context(), start.GetAgent(), box, session)
	session.SetSignIn(nil)
	if err != nil {
		return models.ToStatus(err)
	}
	input, err := userInput(start.GetInput())
	if err != nil {
		return models.ToStatus(err)
	}
	service := s.module.service()
	if service == nil {
		return models.ToStatus(models.Fail(models.CodeUnavailable, "the models module is not running"))
	}
	if !s.module.acquire() {
		return models.ToStatus(models.Fail(models.CodeBusy, "the engine is running as many agents as most_agents_at_once allows; try again shortly"))
	}
	defer s.module.release()

	base, cancel := context.WithCancelCause(stream.Context())
	defer cancel(nil)
	r := newRun(sp, labelsOf(start.GetLabels()), service, s.module.log.Load())
	r.s.session = session
	r.s.counts = s.module.counts.Load()
	session.SetSearch(func(ctx context.Context, query string) (tools.SearchAnswer, error) {
		found, err := r.service.Search(ctx, query, r.labels)
		if errors.Is(err, models.ErrNoWebSearch) {
			return tools.SearchAnswer{}, tools.ErrNoModelSearch
		}
		if err != nil {
			return tools.SearchAnswer{}, err
		}
		r.charge(found.Model, found.Completion)
		answer := tools.SearchAnswer{Summary: found.Completion.Text}
		for _, src := range found.Completion.Sources {
			answer.Sources = append(answer.Sources, tools.SearchSource{URL: src.URL, Title: src.Title, Age: src.Age})
		}
		return answer, nil
	})
	r.formTeam(int(s.module.crewAgents.Load()))
	ctx, stop := context.WithCancelCause(base)
	defer stop(nil)
	go r.clock.watch(ctx, stop)
	closeLog, err := s.module.openLog(ctx, r)
	if err != nil {
		return models.ToStatus(err)
	}
	defer closeLog()
	store, release, err := s.module.recall(ctx, r, service)
	if err != nil {
		return models.ToStatus(err)
	}
	defer release()
	go r.read(ctx, stream, cancel)
	sent := make(chan error, 1)
	go func() { sent <- send(stream, r.events, cancel) }()

	completed, err := r.execute(ctx, input)
	crewAgents := r.endTeam()
	if err == nil {
		r.finish(completed, crewAgents)
		if store != nil {
			r.save(ctx, store, completed)
		}
		r.ended(kindAgent, "ok", "", completed.GetIncomplete())
		final := &agentosv1.AgentEvent{Event: &agentosv1.AgentEvent_Completed{Completed: completed}}
		select {
		case r.events <- final:
		case <-time.After(sendGrace):
		}
	} else {
		if store != nil {
			r.saveStopped(ctx, store, err)
		}
		failed := []any{"reason", reasonOf(ctx, err), "error", stoppedBecause(err)}
		if e, ok := models.AsError(err); ok && e.ForDeveloper != "" {
			failed = append(failed, "for_developer", e.ForDeveloper)
		}
		r.log.Warn("agent run failed", failed...)
		r.ended(kindAgent, "failed", reasonOf(ctx, err), false)
	}
	close(r.events)
	select {
	case sendErr := <-sent:
		if sendErr != nil {
			return sendErr
		}
	case <-time.After(sendGrace):
		r.log.Warn("client stopped reading; the run was closed")
		return transport.Error(codes.DeadlineExceeded, "client_not_reading", "the client stopped reading the run's events")
	}
	if err != nil {
		return runError(ctx, err)
	}
	return nil
}

// finish adds the crew agents' summaries to the result, and the cost of crew agents that ended after the answer.
func (r *run) finish(completed *agentosv1.RunCompleted, crewAgents []*agentosv1.CrewAgentSummary) {
	completed.CrewAgents = crewAgents
	r.s.mu.Lock()
	defer r.s.mu.Unlock()
	completed.Usage, completed.CostUsd, completed.CostKnown = models.ProtoUsage(r.s.usage), r.s.cost, r.s.costKnown
}

// send passes queued events to the client in order; after a failure it drains the queue so the run never blocks.
func send(stream grpc.BidiStreamingServer[agentosv1.AgentClientMessage, agentosv1.AgentEvent],
	events chan *agentosv1.AgentEvent, cancel context.CancelCauseFunc) error {
	for event := range events {
		if err := stream.Send(event); err != nil {
			cancel(err)
			for range events {
			}
			return err
		}
	}
	return nil
}

// read takes the client's messages until it stops sending: tool results, new messages and cancel.
func (r *run) read(ctx context.Context, stream grpc.BidiStreamingServer[agentosv1.AgentClientMessage, agentosv1.AgentEvent], cancel context.CancelCauseFunc) {
	defer close(r.clientDone)
	for {
		msg, err := stream.Recv()
		if err != nil {
			return
		}
		switch m := msg.GetMessage().(type) {
		case *agentosv1.AgentClientMessage_ToolResult:
			r.deliver(m.ToolResult)
		case *agentosv1.AgentClientMessage_Cancel:
			cancel(errCancelled)
			return
		case *agentosv1.AgentClientMessage_AddMessage:
			r.receive(ctx, m.AddMessage)
		case *agentosv1.AgentClientMessage_Approval:
			r.decide(m.Approval)
		default:
			r.log.Info("unexpected message in an agent run was ignored")
		}
	}
}

// tookTooLong tells the person a run ran out of time, and what to do.
const tookTooLong = "This took longer than I'm allowed to spend on it, so I stopped. Please try again; asking for a smaller part " +
	"of the task at a time may help."

// runError maps how a run failed to a status with a stable code.
func runError(ctx context.Context, err error) error {
	switch {
	case errors.Is(context.Cause(ctx), errCancelled):
		return transport.Error(codes.Canceled, "cancelled", "the run was cancelled")
	case errors.Is(context.Cause(ctx), errTimedOut) || errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded):
		return models.ToStatus(&models.Error{Code: models.CodeLimitExceeded, Message: tookTooLong,
			ForDeveloper: "the run reached its timeout_seconds; give the agent more time with its timeout setting if tasks like this need longer."})
	}
	return models.ToStatus(err)
}

// userInput converts the user's message; it must come from the user.
func userInput(m *agentosv1.Message) (models.Message, error) {
	if m == nil {
		return models.Message{}, bad("input is required")
	}
	if m.GetRole() == agentosv1.Role_ROLE_UNSPECIFIED {
		m = &agentosv1.Message{Role: agentosv1.Role_ROLE_USER, Content: m.GetContent()}
	}
	if m.GetRole() != agentosv1.Role_ROLE_USER {
		return models.Message{}, bad("input must be a user message")
	}
	message, err := models.FromProto(m)
	if err != nil {
		return models.Message{}, bad("input: %s", err.Error())
	}
	return message, nil
}

// labelsOf converts the caller's labels; run and agent are set by the engine.
func labelsOf(l *agentosv1.CallLabels) models.Labels {
	return models.Labels{User: l.GetUser(), Thread: l.GetThread()}
}
