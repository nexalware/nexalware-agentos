package models

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"iter"
	"log/slog"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

var (
	errNoFirstText   = errors.New("no text before the attempt deadline")
	errStreamTooLong = errors.New("reply exceeded the stream time limit")
)

// Labels tie a call to the developer's own concepts on usage records.
type Labels struct {
	User   string
	Thread string
	Agent  string
	Run    string
}

// ChatInput is one chat request; nil Fallbacks uses the defaults, empty turns fallback off.
//
// Fields:
//
//	LongReplies: With no MaxTokens, ask each model for up to longReply tokens, within what the catalog
//	  says it can write, instead of its provider's default. Agents use it: a model that thinks before
//	  answering spends part of its reply on thinking, and a step may write a whole file.
//	Thinking: How hard to think, for models that let it be set; others get the request without it.
type ChatInput struct {
	Model          string
	Messages       []Message
	MaxTokens      *int
	Temperature    *float64
	Stop           []string
	Fallbacks      []string
	AllowDowngrade bool
	Labels         Labels
	Tools          []ToolDef
	RequirePrice   bool
	WebSearch      bool
	LongReplies    bool
	Thinking       Thinking
}

// longReply is the most tokens a long reply asks for, where the model can write that many.
const longReply = 20000

// Result is a completed chat call.
type Result struct {
	ID         string
	Model      string
	Provider   string
	Completion Completion
	Fallback   bool
	Downgraded bool
}

// Service answers chat requests with the best available model.
type Service struct {
	current   atomic.Pointer[routing]
	streamMax time.Duration
	sticky    *stickyVoices
	log       *slog.Logger
}

// NewService creates the service.
func NewService(router *Router, runner *Runner, streamMax time.Duration, log *slog.Logger) *Service {
	s := &Service{streamMax: streamMax, sticky: newStickyVoices(stickyIdle), log: log}
	s.Swap(router, runner)
	return s
}

// routing is the configuration in force for one call.
type routing struct {
	router *Router
	runner *Runner
}

// Swap replaces the router and runner; calls already running keep the old ones.
func (s *Service) Swap(router *Router, runner *Runner) {
	s.current.Store(&routing{router: router, runner: runner})
}

// Router returns the router in force.
func (s *Service) Router() *Router {
	return s.current.Load().router
}

// Chat runs a completion, falling back on retryable failures.
func (s *Service) Chat(ctx context.Context, in ChatInput) (Result, error) {
	cfg, routes, err := s.plan(in)
	if err != nil {
		return Result{}, err
	}
	id := newID("chat")
	index, completion, err := run(ctx, cfg.runner, routes, func(actx context.Context, route Route, position int) (Completion, error) {
		started := time.Now()
		completion, err := route.Provider.Complete(actx, s.request(in, route))
		s.record(id, position, route, in.Labels, started, outcomeOf(ctx, err), &completion, err == nil)
		return completion, err
	})
	if err != nil {
		return Result{}, err
	}
	route := routes[index]
	return Result{
		ID:         id,
		Model:      route.Model,
		Provider:   route.Provider.Name(),
		Completion: completion,
		Fallback:   index > 0,
		Downgraded: route.Downgraded,
	}, nil
}

// Stream is a started reply; callers must range over Events or call Close.
type Stream struct {
	ID         string
	Model      string
	Provider   string
	Fallback   bool
	Downgraded bool
	events     iter.Seq2[Event, error]
	close      func()
}

// Events yields text pieces and then the finished reply.
func (st *Stream) Events() iter.Seq2[Event, error] {
	return st.events
}

// Close stops the provider and records the call, if Events did not finish.
func (st *Stream) Close() {
	st.close()
}

// opened is a provider stream whose first event has arrived.
type opened struct {
	next    func() (Event, error, bool)
	stop    func()
	cancel  context.CancelCauseFunc
	ctx     context.Context
	first   Event
	started time.Time
}

// Stream starts a streamed reply.
func (s *Service) Stream(ctx context.Context, in ChatInput) (*Stream, error) {
	cfg, routes, err := s.plan(in)
	if err != nil {
		return nil, err
	}
	id := newID("chat")
	index, o, err := run(ctx, cfg.runner, routes, func(actx context.Context, route Route, position int) (*opened, error) {
		return s.open(ctx, actx, id, route, position, in)
	})
	if err != nil {
		return nil, err
	}
	route := routes[index]
	return s.relay(id, route, index+1, in.Labels, o), nil
}

// open starts one provider stream and waits for its first event.
func (s *Service) open(ctx, actx context.Context, id string, route Route, position int, in ChatInput) (*opened, error) {
	started := time.Now()
	reqCtx, cancel := context.WithCancelCause(ctx)
	detach := context.AfterFunc(actx, func() { cancel(errNoFirstText) })
	next, stop := iter.Pull2(route.Provider.Stream(reqCtx, s.request(in, route)))
	first, err, ok := next()
	detach()
	if err == nil && !ok {
		err = providerError(CodeBadResponse, route.Provider.Name(), "provider stream was empty", 0, nil)
	}
	if err != nil {
		stop()
		if errors.Is(context.Cause(reqCtx), errNoFirstText) && ctx.Err() == nil {
			err = providerError(CodeTimeout, route.Provider.Name(), "provider timed out", 0, err)
		}
		cancel(nil)
		s.record(id, position, route, in.Labels, started, outcomeOf(ctx, err), nil, false)
		return nil, err
	}
	return &opened{next: next, stop: stop, cancel: cancel, ctx: reqCtx, first: first, started: started}, nil
}

// relay passes a started stream on and records it once, however it ends.
func (s *Service) relay(id string, route Route, position int, labels Labels, o *opened) *Stream {
	outcome := "cancelled"
	var end *Completion
	timer := time.AfterFunc(s.streamMax, func() { o.cancel(errStreamTooLong) })
	finish := sync.OnceFunc(func() {
		timer.Stop()
		o.stop()
		o.cancel(nil)
		s.record(id, position, route, labels, o.started, outcome, end, end != nil)
	})
	events := func(yield func(Event, error) bool) {
		defer finish()
		event, err, ok := o.first, error(nil), true
		for ok {
			if err != nil {
				if errors.Is(context.Cause(o.ctx), errStreamTooLong) {
					err = providerError(CodeTimeout, route.Provider.Name(), "reply exceeded the stream time limit", 0, err)
				}
				outcome = outcomeOf(o.ctx, err)
				yield(Event{}, err)
				return
			}
			if event.End != nil {
				end, outcome = event.End, "ok"
			}
			if event.Text == "" && event.End == nil {
				event, err, ok = o.next()
				continue
			}
			if !yield(event, nil) {
				if end == nil {
					outcome = "cancelled"
				}
				return
			}
			event, err, ok = o.next()
		}
	}
	return &Stream{
		ID:         id,
		Model:      route.Model,
		Provider:   route.Provider.Name(),
		Fallback:   position > 1,
		Downgraded: route.Downgraded,
		events:     events,
		close:      finish,
	}
}

// plan validates the input and lists the routes to try.
func (s *Service) plan(in ChatInput) (*routing, []Route, error) {
	if len(in.Messages) == 0 {
		return nil, nil, invalidRequest("messages must not be empty")
	}
	if len(in.Stop) > 4 {
		return nil, nil, invalidRequest("at most 4 stop sequences")
	}
	for _, m := range in.Messages {
		if m.Role != RoleUser && m.HasImages() {
			return nil, nil, invalidRequest("only user messages may contain images")
		}
	}
	cfg := s.current.Load()
	needs := NeedsOf(in.Messages, in.MaxTokens, in.Stop)
	needs.Tools = len(in.Tools) > 0
	needs.Priced = in.RequirePrice
	needs.WebSearch = in.WebSearch
	needs.Commands = slices.ContainsFunc(in.Tools, func(t ToolDef) bool { return t.Name == CommandTool })
	for _, t := range in.Tools {
		needs.Tokens += int64(len(t.Name)+len(t.Description)+len(t.Parameters)) / charsPerToken
	}
	routes, err := cfg.router.Plan(in.Model, needs, in.Fallbacks, in.AllowDowngrade)
	return cfg, routes, err
}

// request builds the provider request for one route.
func (s *Service) request(in ChatInput, route Route) Request {
	maxTokens := in.MaxTokens
	m, known := s.Router().Catalog().Lookup(route.Model)
	if maxTokens == nil && in.LongReplies && known && m.MaxOutputTokens > 0 {
		maxTokens = new(int(min(m.MaxOutputTokens, longReply)))
	}
	thinking := in.Thinking
	if !slices.Contains(m.Thinking, string(thinking)) {
		thinking = ""
	}
	return Request{
		Model:       route.Native,
		Messages:    in.Messages,
		MaxTokens:   maxTokens,
		Temperature: in.Temperature,
		Stop:        in.Stop,
		Tools:       in.Tools,
		WebSearch:   in.WebSearch,
		Thinking:    thinking,
	}
}

// record writes the usage record of one chat attempt.
func (s *Service) record(id string, position int, route Route, labels Labels, started time.Time,
	outcome string, completion *Completion, succeeded bool) {
	var extra []any
	if succeeded && completion != nil {
		extra = append(extra,
			"served_model", completion.Model,
			"provider_response_id", completion.ResponseID,
			"finish_reason", string(completion.FinishReason),
			"input_tokens", completion.Usage.InputTokens,
			"output_tokens", completion.Usage.OutputTokens,
			"cache_read_tokens", completion.Usage.CacheReadTokens,
			"cache_write_tokens", completion.Usage.CacheWriteTokens)
	}
	s.recordCall(id, "chat", position, route, labels, started, outcome, extra...)
}

// recordCall writes one usage record; content, audio and text are never included.
func (s *Service) recordCall(id, operation string, position int, route Route, labels Labels,
	started time.Time, outcome string, extra ...any) {
	attrs := []any{
		"call_id", id,
		"operation", operation,
		"attempt", position,
		"provider", route.Provider.Name(),
		"model", route.Model,
		"outcome", outcome,
		"duration_ms", time.Since(started).Milliseconds(),
		"downgraded", route.Downgraded,
		"user", labels.User,
		"thread", labels.Thread,
		"agent", labels.Agent,
		"run", labels.Run,
	}
	s.log.Info("usage", append(attrs, extra...)...)
}

// outcomeOf names how a call ended, for usage records.
func outcomeOf(ctx context.Context, err error) string {
	if err == nil {
		return "ok"
	}
	if ctx.Err() == context.Canceled || errors.Is(err, context.Canceled) {
		return "cancelled"
	}
	if e, ok := AsError(err); ok {
		return string(e.Code)
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return string(CodeTimeout)
	}
	return "internal_error"
}

// newID returns a random id with a type prefix, e.g. "chat_9f2c…".
func newID(prefix string) string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}
