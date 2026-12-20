package agents

import (
	"context"
	"errors"
	"fmt"
	"iter"
	"log/slog"
	"net"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

const testCatalog = `
[[chat]]
model = "alpha/m"
tier = "standard"
context_window = 100_000
features = ["tools"]
price = { input = 1, output = 2 }

[[chat]]
model = "beta/m"
tier = "standard"
context_window = 100_000
features = ["tools"]
price = { input = 1, output = 2 }

[[chat]]
model = "alpha/s"
tier = "small"
context_window = 100_000
features = ["tools"]
price = { input = 1, output = 2 }
`

type reply func(req models.Request) (models.Completion, error)

type fakeProvider struct {
	name     string
	delay    time.Duration
	between  time.Duration
	slowText string
	mu       sync.Mutex
	reply    reply
	seen     []models.Request
}

func (p *fakeProvider) Name() string { return p.name }

func (p *fakeProvider) answer(ctx context.Context, req models.Request) (models.Completion, error) {
	p.mu.Lock()
	p.seen = append(p.seen, req)
	fn := p.reply
	p.mu.Unlock()
	if p.delay > 0 {
		select {
		case <-time.After(p.delay):
		case <-ctx.Done():
			return models.Completion{}, ctx.Err()
		}
	}
	return fn(req)
}

func (p *fakeProvider) Complete(ctx context.Context, req models.Request) (models.Completion, error) {
	return p.answer(ctx, req)
}

func (p *fakeProvider) Stream(ctx context.Context, req models.Request) iter.Seq2[models.Event, error] {
	return func(yield func(models.Event, error) bool) {
		c, err := p.answer(ctx, req)
		if err != nil {
			yield(models.Event{}, err)
			return
		}
		if c.Text != "" {
			half := len(c.Text) / 2
			if !yield(models.Event{Text: c.Text[:half]}, nil) {
				return
			}
			pause := p.between
			if p.slowText != "" && c.Text != p.slowText {
				pause = 0
			}
			select {
			case <-time.After(pause):
			case <-ctx.Done():
				yield(models.Event{}, ctx.Err())
				return
			}
			if !yield(models.Event{Text: c.Text[half:]}, nil) {
				return
			}
		}
		end := c
		end.Text = ""
		yield(models.Event{End: &end}, nil)
	}
}

func (p *fakeProvider) requests() []models.Request {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]models.Request(nil), p.seen...)
}

type harness struct {
	client agentosv1.EngineClient
	module *Module
	alpha  *fakeProvider
	beta   *fakeProvider
	folder string
}

func newHarness(t *testing.T, alpha, beta reply) *harness {
	t.Helper()
	return newHarnessWith(t, testCatalog, alpha, beta)
}

func newHarnessWith(t *testing.T, catalogText string, alpha, beta reply) *harness {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	catalog, err := models.LoadCatalog([]byte(catalogText))
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{alpha: &fakeProvider{name: "alpha", reply: alpha}, beta: &fakeProvider{name: "beta", reply: beta}}
	router := models.NewRouter([]models.Provider{h.alpha, h.beta}, catalog, nil, log)
	runner := models.NewRunner(models.NewHealth(100, time.Minute, time.Now, log), time.Minute, 0, log)
	service := models.NewService(router, runner, time.Minute, log)
	h.module = &Module{service: func() *models.Service { return service }}
	h.module.limit.Store(defaultMaxRuns)
	h.module.crewAgents.Store(-1)
	h.module.log.Store(log)

	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	agentosv1.RegisterEngineServer(server, &rpc{module: h.module})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///agents",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	h.client = agentosv1.NewEngineClient(conn)
	return h
}

func usage() models.Usage {
	return models.Usage{InputTokens: 1000, OutputTokens: 100}
}

func say(text string) reply {
	return func(models.Request) (models.Completion, error) {
		return models.Completion{Text: text, FinishReason: models.FinishStop, Usage: usage()}, nil
	}
}

func callThenSay(tool, arguments, text string) reply {
	return func(req models.Request) (models.Completion, error) {
		if toolResults(req) == 0 {
			return models.Completion{Text: "Let me check.", Usage: usage(), ToolCalls: []models.ToolCall{{ID: "m1", Name: tool, Arguments: arguments}}}, nil
		}
		return models.Completion{Text: text, FinishReason: models.FinishStop, Usage: usage()}, nil
	}
}

func toolResults(req models.Request) int {
	n := 0
	for _, m := range req.Messages {
		if m.Role == models.RoleTool {
			n++
		}
	}
	return n
}

func lastToolResult(req models.Request) models.Message {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == models.RoleTool {
			return req.Messages[i]
		}
	}
	return models.Message{}
}

const weatherSchema = `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false}`

func agentSpec(name string, tools ...string) *agentosv1.AgentSpec {
	a := &agentosv1.AgentSpec{Name: name, Model: "nexalware/standard", Instructions: "Be brief."}
	for _, t := range tools {
		a.Tools = append(a.Tools, &agentosv1.ToolSpec{
			Name: t, Description: "Weather in a city.", ParametersJson: weatherSchema,
			Kind: &agentosv1.ToolSpec_Function{Function: &agentosv1.FunctionTool{}},
		})
	}
	return a
}

type outcome struct {
	events    []*agentosv1.AgentEvent
	text      string
	toolCalls []*agentosv1.ToolCallRequested
	completed *agentosv1.RunCompleted
	err       error
}

type toolFunc func(arguments string) (string, error)

func addMessage(text string, interrupt bool) *agentosv1.AgentClientMessage {
	return &agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_AddMessage{AddMessage: &agentosv1.AddMessage{
		Message:   &agentosv1.Message{Role: agentosv1.Role_ROLE_USER, Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: text}}}},
		Interrupt: interrupt,
	}}}
}

func lastUserText(req models.Request) string {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		if req.Messages[i].Role == models.RoleUser {
			return req.Messages[i].Text()
		}
	}
	return ""
}

func progressKinds(events []*agentosv1.AgentEvent, kind agentosv1.ProgressKind) int {
	n := 0
	for _, e := range events {
		if e.GetProgress().GetKind() == kind {
			n++
		}
	}
	return n
}

func start(t *testing.T, ctx context.Context, h *harness, a *agentosv1.AgentSpec, question string) grpc.BidiStreamingClient[agentosv1.AgentClientMessage, agentosv1.AgentEvent] {
	t.Helper()
	return startIn(t, ctx, h, a, question, "t1")
}

func startIn(t *testing.T, ctx context.Context, h *harness, a *agentosv1.AgentSpec, question, thread string) grpc.BidiStreamingClient[agentosv1.AgentClientMessage, agentosv1.AgentEvent] {
	t.Helper()
	stream, err := h.client.RunAgent(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Start{Start: &agentosv1.StartRun{
		Agent:  a,
		Input:  &agentosv1.Message{Role: agentosv1.Role_ROLE_USER, Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: question}}}},
		Labels: &agentosv1.CallLabels{User: "u1", Thread: thread},
		Folder: h.folder,
	}}})
	if err != nil {
		t.Fatal(err)
	}
	return stream
}

func drive(stream grpc.BidiStreamingClient[agentosv1.AgentClientMessage, agentosv1.AgentEvent], tools map[string]toolFunc) outcome {
	var out outcome
	var sendMu sync.Mutex
	var text strings.Builder
	for {
		event, err := stream.Recv()
		if err != nil {
			out.err = err
			out.text = text.String()
			return out
		}
		out.events = append(out.events, event)
		switch e := event.GetEvent().(type) {
		case *agentosv1.AgentEvent_Text:
			text.WriteString(e.Text.GetText())
		case *agentosv1.AgentEvent_ToolCall:
			out.toolCalls = append(out.toolCalls, e.ToolCall)
			fn, ok := tools[e.ToolCall.GetTool()]
			if !ok {
				continue
			}
			call := e.ToolCall
			go func() {
				result := &agentosv1.ToolResult{CallId: call.GetCallId()}
				if output, err := fn(call.GetArgumentsJson()); err != nil {
					result.Result = &agentosv1.ToolResult_Error{Error: err.Error()}
				} else {
					result.Result = &agentosv1.ToolResult_OutputJson{OutputJson: output}
				}
				sendMu.Lock()
				defer sendMu.Unlock()
				_ = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_ToolResult{ToolResult: result}})
			}()
		case *agentosv1.AgentEvent_Completed:
			out.completed = e.Completed
			out.text = text.String()
			_, out.err = stream.Recv()
			if errors.Is(out.err, errEOF) || out.err == nil || strings.Contains(out.err.Error(), "EOF") {
				out.err = nil
			}
			return out
		}
	}
}

var errEOF = errors.New("EOF")

func reason(err error) string {
	st, ok := status.FromError(err)
	if !ok {
		return ""
	}
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info.GetReason()
		}
	}
	return st.Code().String()
}

func weather(string) (string, error) {
	return `{"temp_c":31}`, nil
}

func TestAnswersWithoutTools(t *testing.T) {
	h := newHarness(t, say("Hello there."), say("unused"))

	out := drive(start(t, t.Context(), h, agentSpec("crew_agent"), "Hi"), nil)

	if out.err != nil || out.completed.GetText() != "Hello there." || out.text != "Hello there." {
		t.Fatalf("out = %+v", out)
	}
	if _, ok := out.events[0].GetEvent().(*agentosv1.AgentEvent_Started); !ok {
		t.Fatalf("first event = %v", out.events[0])
	}
	if c := out.completed; c.GetSteps() != 1 || !c.GetCostKnown() || c.GetCostUsd() <= 0 || c.GetIncomplete() {
		t.Fatalf("completed = %v", c)
	}
	system := h.alpha.requests()[0].Messages[0].Text()
	if !strings.HasPrefix(system, "Be brief.") || !strings.Contains(system, dataNote) {
		t.Fatalf("system = %q", system)
	}
}

func TestRunsAToolAndAnswers(t *testing.T) {
	h := newHarness(t, callThenSay("weather", `{"city":"Lagos"}`, "It is 31°C in Lagos."), say("unused"))

	out := drive(start(t, t.Context(), h, agentSpec("crew_agent", "weather"), "Weather in Lagos?"), map[string]toolFunc{"weather": weather})

	if out.err != nil || out.completed.GetText() != "It is 31°C in Lagos." {
		t.Fatalf("out = %+v", out)
	}
	if len(out.toolCalls) != 1 || out.toolCalls[0].GetArgumentsJson() != `{"city":"Lagos"}` || out.toolCalls[0].GetIdempotencyKey() == "" {
		t.Fatalf("tool calls = %v", out.toolCalls)
	}
	c := out.completed
	if c.GetSteps() != 2 || c.GetToolCalls() != 1 || len(c.GetUpdates()) != 1 || c.GetUpdates()[0] != "Let me check." {
		t.Fatalf("completed = %v", c)
	}
	second := h.alpha.requests()[1]
	if result := lastToolResult(second); result.ToolCallID != "m1" || result.IsError || result.Text() != `{"temp_c":31}` {
		t.Fatalf("tool result = %+v", result)
	}
	if len(second.Tools) != 1 || second.Tools[0].Name != "weather" {
		t.Fatalf("tools = %+v", second.Tools)
	}
}

func TestBadArgumentsAndUnknownToolsNeverReachTheSDK(t *testing.T) {
	calls := []models.ToolCall{
		{ID: "a", Name: "weather", Arguments: `{"city":5}`},
		{ID: "b", Name: "weather", Arguments: `not json`},
		{ID: "c", Name: "launch_rockets", Arguments: `{}`},
	}
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if toolResults(req) == 0 {
			return models.Completion{Usage: usage(), ToolCalls: calls}, nil
		}
		return models.Completion{Text: "Sorry.", Usage: usage()}, nil
	}, say("unused"))

	out := drive(start(t, t.Context(), h, agentSpec("crew_agent", "weather"), "Weather?"), map[string]toolFunc{"weather": weather})

	if out.err != nil || len(out.toolCalls) != 0 || out.completed.GetToolCalls() != 0 {
		t.Fatalf("out = %+v", out)
	}
	results := h.alpha.requests()[1].Messages
	want := []string{"do not match the tool's schema", "not valid JSON", `no tool named "launch_rockets"`}
	for i, w := range want {
		m := results[len(results)-3+i]
		if !m.IsError || !strings.Contains(m.Text(), w) {
			t.Errorf("result %d = %+v, want %q", i, m, w)
		}
	}
}

func TestToolErrorsAndSlowToolsGoBackToTheModel(t *testing.T) {
	defer func(old time.Duration) { toolTimeout = old }(toolTimeout)
	toolTimeout = 200 * time.Millisecond
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if toolResults(req) == 0 {
			return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{
				{ID: "a", Name: "broken", Arguments: `{"city":"Lagos"}`},
				{ID: "b", Name: "slow", Arguments: `{"city":"Abuja"}`},
			}}, nil
		}
		return models.Completion{Text: "Neither worked.", Usage: usage()}, nil
	}, say("unused"))
	tools := map[string]toolFunc{"broken": func(string) (string, error) { return "", errors.New("service down") }}

	out := drive(start(t, t.Context(), h, agentSpec("crew_agent", "broken", "slow"), "Weather?"), tools)

	if out.err != nil || out.completed.GetText() != "Neither worked." {
		t.Fatalf("out = %+v", out)
	}
	results := h.alpha.requests()[1].Messages
	broken, slow := results[len(results)-2], results[len(results)-1]
	if !broken.IsError || broken.Text() != "Error: service down" || !slow.IsError || !strings.Contains(slow.Text(), "did not answer in time") {
		t.Fatalf("results = %+v / %+v", broken, slow)
	}
}

func TestStepLimitAsksForAnAnswer(t *testing.T) {
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		return models.Completion{Text: fmt.Sprintf("Partial after %d.", toolResults(req)), Usage: usage(),
			ToolCalls: []models.ToolCall{{ID: fmt.Sprint(toolResults(req)), Name: "weather", Arguments: `{"city":"Kano"}`}}}, nil
	}, say("unused"))
	a := agentSpec("crew_agent", "weather")
	steps := int32(3)
	a.Limits = &agentosv1.AgentLimits{MaxSteps: &steps}

	out := drive(start(t, t.Context(), h, a, "Weather?"), map[string]toolFunc{"weather": weather})

	if out.err != nil || !out.completed.GetIncomplete() || out.completed.GetText() != "Partial after 2." || out.completed.GetSteps() != 3 {
		t.Fatalf("out = %+v", out)
	}
	last := h.alpha.requests()[2].Messages
	if !strings.Contains(last[len(last)-1].Text(), "Do not call any more tools") {
		t.Fatalf("last step did not ask for an answer: %+v", last[len(last)-1])
	}
}

func TestCostLimitStopsTheRun(t *testing.T) {
	h := newHarness(t, callThenSay("weather", `{"city":"Lagos"}`, "unused"), say("unused"))
	a := agentSpec("crew_agent", "weather")
	budget := 0.0005
	a.Limits = &agentosv1.AgentLimits{MaxCostUsd: &budget}

	out := drive(start(t, t.Context(), h, a, "Weather?"), map[string]toolFunc{"weather": weather})

	if reason(out.err) != "limit_exceeded" || !strings.Contains(out.err.Error(), "cost limit of $0.0005. Ask me to continue") ||
		strings.Contains(out.err.Error(), "max_cost_usd") {
		t.Fatalf("err = %v", out.err)
	}
}

func TestRunTimeoutEndsTheRun(t *testing.T) {
	h := newHarness(t, callThenSay("weather", `{"city":"Lagos"}`, "unused"), say("unused"))
	a := agentSpec("crew_agent", "weather")
	timeout := 1.0
	a.Limits = &agentosv1.AgentLimits{TimeoutSeconds: &timeout}
	began := time.Now()

	out := drive(start(t, t.Context(), h, a, "Weather?"), nil)

	if reason(out.err) != "limit_exceeded" || time.Since(began) > 5*time.Second {
		t.Fatalf("err = %v after %s", out.err, time.Since(began))
	}
}

func TestCancelStopsTheRun(t *testing.T) {
	h := newHarness(t, callThenSay("weather", `{"city":"Lagos"}`, "unused"), say("unused"))
	stream := start(t, t.Context(), h, agentSpec("crew_agent", "weather"), "Weather?")
	for {
		event, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if event.GetToolCall() != nil {
			break
		}
	}

	if err := stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Cancel{Cancel: &agentosv1.CancelRun{}}}); err != nil {
		t.Fatal(err)
	}
	out := drive(stream, nil)

	if status.Code(out.err) != codes.Canceled || reason(out.err) != "cancelled" {
		t.Fatalf("err = %v", out.err)
	}
}

func TestAnotherModelContinuesMidRun(t *testing.T) {
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if toolResults(req) == 0 {
			return models.Completion{Text: "Checking.", Usage: usage(), ToolCalls: []models.ToolCall{{ID: "m1", Name: "weather", Arguments: `{"city":"Lagos"}`}}}, nil
		}
		return models.Completion{}, models.Fail(models.CodeUnavailable, "alpha is down")
	}, say("Beta finished: 31°C."))
	h.alpha.reply = func(req models.Request) (models.Completion, error) {
		if toolResults(req) == 0 {
			return models.Completion{Text: "Checking.", Usage: usage(), ToolCalls: []models.ToolCall{{ID: "m1", Name: "weather", Arguments: `{"city":"Lagos"}`}}}, nil
		}
		return models.Completion{}, &models.Error{Code: models.CodeUnavailable, Message: "alpha is down", Retryable: true}
	}

	out := drive(start(t, t.Context(), h, agentSpec("crew_agent", "weather"), "Weather?"), map[string]toolFunc{"weather": weather})

	if out.err != nil || out.completed.GetText() != "Beta finished: 31°C." {
		t.Fatalf("out = %+v", out)
	}
	took := h.beta.requests()
	if len(took) != 1 {
		t.Fatalf("beta requests = %d", len(took))
	}
	history := took[0].Messages
	assistant := history[len(history)-2]
	if len(assistant.ToolCalls) != 1 || assistant.ToolCalls[0].ID != "m1" || lastToolResult(took[0]).Text() != `{"temp_c":31}` {
		t.Fatalf("beta did not get the full history: %+v", history)
	}
}

func TestBadStartsAreRefused(t *testing.T) {
	h := newHarness(t, say("unused"), say("unused"))
	withTool := func(change func(*agentosv1.ToolSpec)) *agentosv1.AgentSpec {
		a := agentSpec("crew_agent", "weather")
		change(a.Tools[0])
		return a
	}
	cases := map[string]*agentosv1.AgentSpec{
		"no name":            {Name: ""},
		"bad name":           {Name: "has space"},
		"duplicate tool":     agentSpec("crew_agent", "weather", "weather"),
		"no description":     withTool(func(t *agentosv1.ToolSpec) { t.Description = "" }),
		"schema not object":  withTool(func(t *agentosv1.ToolSpec) { t.ParametersJson = `{"type":"string"}` }),
		"schema not json":    withTool(func(t *agentosv1.ToolSpec) { t.ParametersJson = `{` }),
		"schema reads files": withTool(func(t *agentosv1.ToolSpec) { t.ParametersJson = `{"type":"object","$ref":"file:///etc/passwd"}` }),
		"schema reads web": withTool(func(t *agentosv1.ToolSpec) {
			t.ParametersJson = `{"type":"object","$ref":"https://example.com/s.json"}`
		}),
		"unknown builtin": withTool(func(t *agentosv1.ToolSpec) {
			t.Kind = &agentosv1.ToolSpec_Builtin{Builtin: &agentosv1.BuiltinTool{Name: "teleport"}}
		}),
	}
	for name, a := range cases {
		t.Run(name, func(t *testing.T) {
			out := drive(start(t, t.Context(), h, a, "Hi"), nil)
			if reason(out.err) != "invalid_request" {
				t.Fatalf("err = %v", out.err)
			}
		})
	}
	stream, err := h.client.RunAgent(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_ = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Cancel{Cancel: &agentosv1.CancelRun{}}})
	if out := drive(stream, nil); reason(out.err) != "invalid_request" {
		t.Fatalf("start not first: %v", out.err)
	}
	if len(h.alpha.requests()) != 0 {
		t.Fatal("a refused run called a model")
	}
}

func TestBusyIsRefusedNotQueued(t *testing.T) {
	h := newHarness(t, callThenSay("weather", `{"city":"Lagos"}`, "done"), say("unused"))
	h.module.limit.Store(1)
	stuck := start(t, t.Context(), h, agentSpec("first", "weather"), "Weather?")
	for {
		event, err := stuck.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if event.GetToolCall() != nil {
			break
		}
	}

	out := drive(start(t, t.Context(), h, agentSpec("second"), "Hi"), nil)

	if reason(out.err) != "engine_busy" {
		t.Fatalf("err = %v", out.err)
	}
}

func TestRunsDoNotSlowEachOther(t *testing.T) {
	h := newHarness(t, nil, say("unused"))
	h.alpha.delay = 20 * time.Millisecond
	h.alpha.reply = func(req models.Request) (models.Completion, error) {
		if toolResults(req) == 0 {
			return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{{ID: "m1", Name: "weather", Arguments: `{"city":"Lagos"}`}}}, nil
		}
		return models.Completion{Text: "31°C.", Usage: usage()}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	blocked := start(t, ctx, h, agentSpec("waits-for-a-tool", "weather"), "Weather?")
	go drive(blocked, nil)
	notReading := start(t, ctx, h, agentSpec("client-not-reading", "weather"), "Weather?")
	_ = notReading

	const runs = 40
	began := time.Now()
	var wg sync.WaitGroup
	errs := make(chan error, runs)
	for i := range runs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out := drive(start(t, ctx, h, agentSpec(fmt.Sprintf("fast-%d", i), "weather"), "Weather?"), map[string]toolFunc{"weather": weather})
			if out.err != nil || out.completed.GetText() != "31°C." {
				errs <- fmt.Errorf("run %d: text %q err %v", i, out.completed.GetText(), out.err)
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
	limit := 2 * time.Second
	if runtime.GOOS == "windows" {
		limit = 10 * time.Second
	}
	if took := time.Since(began); took > limit {
		t.Fatalf("%d runs took %s next to a stuck run and a client that does not read", runs, took)
	}
	t.Logf("%d runs of 2 model calls and 1 tool call each took %s", runs, time.Since(began).Round(time.Millisecond))
}

func TestSplitCharactersAreJoinedBeforeSending(t *testing.T) {
	var j utf8Joiner
	degree := "°"
	got := j.add("31"+degree[:1]) + j.add(degree[1:]+"C") + j.flush()
	if got != "31°C" {
		t.Fatalf("got %q", got)
	}
	if got := j.add("bad \xff end") + j.flush(); got != "bad � end" {
		t.Fatalf("invalid bytes = %q", got)
	}
	if got := j.add("cut " + degree[:1]); got != "cut " || j.flush() != "�" {
		t.Fatalf("unfinished character = %q", got)
	}
}

func TestMessageDuringAToolJoinsTheNextStep(t *testing.T) {
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if toolResults(req) == 0 {
			return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{{ID: "m1", Name: "weather", Arguments: `{"city":"Lagos"}`}}}, nil
		}
		return models.Completion{Text: "Lagos 31°C; Kano noted.", Usage: usage()}, nil
	}, say("unused"))
	stream := start(t, t.Context(), h, agentSpec("crew_agent", "weather"), "Weather in Lagos?")
	tools := map[string]toolFunc{"weather": func(string) (string, error) {
		_ = stream.Send(addMessage("Also Kano, please.", false))
		time.Sleep(50 * time.Millisecond)
		return `{"temp_c":31}`, nil
	}}

	out := drive(stream, tools)

	if out.err != nil || out.completed.GetText() != "Lagos 31°C; Kano noted." {
		t.Fatalf("out = %+v", out)
	}
	second := h.alpha.requests()[1].Messages
	n := len(second)
	if second[n-2].Role != models.RoleTool || second[n-1].Role != models.RoleUser || second[n-1].Text() != "Also Kano, please." {
		t.Fatalf("history = %+v", second[n-2:])
	}
	if progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_MESSAGE_RECEIVED) != 1 {
		t.Fatal("the message was not confirmed")
	}
}

func TestMessageDuringTheAnswerIsAnsweredToo(t *testing.T) {
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if lastUserText(req) == "And Kano?" {
			return models.Completion{Text: "Kano is 35°C.", Usage: usage()}, nil
		}
		return models.Completion{Text: "Lagos is 31°C.", Usage: usage()}, nil
	}, say("unused"))
	h.alpha.between = 200 * time.Millisecond
	stream := start(t, t.Context(), h, agentSpec("crew_agent"), "Weather in Lagos?")
	var out outcome
	for {
		event, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if event.GetText() != nil {
			if err := stream.Send(addMessage("And Kano?", false)); err != nil {
				t.Fatal(err)
			}
			out = drive(stream, nil)
			break
		}
	}

	c := out.completed
	if out.err != nil || c.GetText() != "Kano is 35°C." || len(c.GetUpdates()) != 1 || c.GetUpdates()[0] != "Lagos is 31°C." {
		t.Fatalf("out = %+v, completed %v", out, c)
	}
	second := h.alpha.requests()[1].Messages
	n := len(second)
	if second[n-2].Role != models.RoleAssistant || second[n-2].Text() != "Lagos is 31°C." || second[n-1].Text() != "And Kano?" {
		t.Fatalf("history = %+v", second)
	}
}

func TestInterruptStopsTheReplyAtOnce(t *testing.T) {
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if lastUserText(req) == "Stop. Use Fahrenheit." {
			return models.Completion{Text: "88°F.", Usage: usage()}, nil
		}
		return models.Completion{Text: "A very long answer in Celsius...", Usage: usage()}, nil
	}, say("unused"))
	h.alpha.between, h.alpha.slowText = 10*time.Second, "A very long answer in Celsius..."
	stream := start(t, t.Context(), h, agentSpec("crew_agent"), "Weather in Lagos?")
	began := time.Now()
	for {
		event, err := stream.Recv()
		if err != nil {
			t.Fatal(err)
		}
		if event.GetText() != nil {
			break
		}
	}

	if err := stream.Send(addMessage("Stop. Use Fahrenheit.", true)); err != nil {
		t.Fatal(err)
	}
	out := drive(stream, nil)

	if out.err != nil || out.completed.GetText() != "88°F." || time.Since(began) > 3*time.Second {
		t.Fatalf("out = %+v after %s", out, time.Since(began))
	}
}

func TestTooManyWaitingMessagesAreRefusedNotDropped(t *testing.T) {
	h := newHarness(t, callThenSay("weather", `{"city":"Lagos"}`, "Done."), say("unused"))
	stream := start(t, t.Context(), h, agentSpec("crew_agent", "weather"), "Weather?")
	tools := map[string]toolFunc{"weather": func(string) (string, error) {
		for i := range maxWaiting + 4 {
			_ = stream.Send(addMessage(fmt.Sprintf("note %d", i), false))
		}
		time.Sleep(100 * time.Millisecond)
		return `{"temp_c":31}`, nil
	}}

	out := drive(stream, tools)

	if out.err != nil {
		t.Fatal(out.err)
	}
	received := progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_MESSAGE_RECEIVED)
	refused := progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_MESSAGE_REFUSED)
	if received != maxWaiting || refused != 4 {
		t.Fatalf("received %d, refused %d", received, refused)
	}
}

func TestANewMessageGetsFreshSteps(t *testing.T) {
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if strings.Contains(lastUserText(req), "Do not call any more tools") {
			return models.Completion{Text: "Out of steps.", Usage: usage()}, nil
		}
		return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{{ID: fmt.Sprint(toolResults(req)), Name: "weather", Arguments: `{"city":"Kano"}`}}}, nil
	}, say("unused"))
	a := agentSpec("crew_agent", "weather")
	steps := int32(2)
	a.Limits = &agentosv1.AgentLimits{MaxSteps: &steps}
	stream := start(t, t.Context(), h, a, "Weather?")
	var once sync.Once
	tools := map[string]toolFunc{"weather": func(string) (string, error) {
		once.Do(func() { _ = stream.Send(addMessage("Also Abuja.", false)) })
		time.Sleep(50 * time.Millisecond)
		return `{"temp_c":31}`, nil
	}}

	out := drive(stream, tools)

	if out.err != nil || out.completed.GetText() != "Out of steps." || len(h.alpha.requests()) != 3 {
		t.Fatalf("out = %+v, requests %d", out, len(h.alpha.requests()))
	}
}

func TestDefaultModelIsTheAgentAlias(t *testing.T) {
	h := newHarness(t, say("Hi."), say("unused"))
	a := agentSpec("crew_agent")
	a.Model = ""

	out := drive(start(t, t.Context(), h, a, "Hi"), nil)

	if out.err != nil || out.completed.GetText() != "Hi." {
		t.Fatalf("out = %+v", out)
	}
	if started := out.events[0].GetStarted(); started.GetModel() != "alpha/m" || started.GetAdvice() != "" {
		t.Fatalf("started = %v", started)
	}
}

func TestAdviceWhenTheModelCannotLeadCrewAgents(t *testing.T) {
	h := newHarness(t, say("Hi."), say("unused"))
	zero := int32(0)
	cases := []struct {
		name       string
		model      string
		crewAgents *int32
		want       string
	}{
		{"tier without leaders", "nexalware/standard", nil, "The nexalware/standard models are not yet tested at splitting big tasks"},
		{"small catalog model", "alpha/s", nil, "alpha/s is fast and cheap but not reliable at splitting big tasks"},
		{"unknown model", "alpha/custom", nil, "alpha/custom is not yet tested"},
		{"crew agents off", "alpha/s", &zero, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			a := agentSpec("crew_agent")
			a.Model, a.CrewAgents = c.model, c.crewAgents

			out := drive(start(t, t.Context(), h, a, "Hi"), nil)

			advice := out.events[0].GetStarted().GetAdvice()
			if out.err != nil || !strings.HasPrefix(advice, c.want) || (c.want == "") != (advice == "") {
				t.Fatalf("advice = %q, err = %v", advice, out.err)
			}
			if c.want != "" && !strings.Contains(advice, "nexalware/agent") {
				t.Fatalf("advice does not name the better model: %q", advice)
			}
		})
	}
}

func TestCrewAgentsOutOfRangeAreRefused(t *testing.T) {
	h := newHarness(t, say("Hi."), say("unused"))
	many := int32(17)
	a := agentSpec("crew_agent")
	a.CrewAgents = &many

	out := drive(start(t, t.Context(), h, a, "Hi"), nil)

	if status.Code(out.err) != codes.InvalidArgument || !strings.Contains(out.err.Error(), "crew_agents must be between 0 and 16") {
		t.Fatalf("err = %v", out.err)
	}
}

func withMemory(t *testing.T, h *harness, settings memory.Settings) {
	t.Helper()
	if settings.Path == "" && settings.Store == "" {
		settings.Path = filepath.Join(t.TempDir(), "agentos.db")
	}
	mem := memory.NewModule()
	if err := mem.Start(t.Context(), kernel.Env{Settings: &settings}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mem.Stop(context.Background()) })
	h.module.memory = mem
}

func texts(req models.Request) []string {
	var all []string
	for _, m := range req.Messages[1:] {
		all = append(all, string(m.Role)+":"+m.Text())
	}
	return all
}

func TestRemembersTheThread(t *testing.T) {
	h := newHarness(t, callThenSay("weather", `{"city":"Lagos"}`, "It is 31°C in Lagos."), say("unused"))
	withMemory(t, h, memory.Settings{})
	a := agentSpec("crew_agent", "weather")
	a.Memory = true
	tools := map[string]toolFunc{"weather": weather}

	first := drive(startIn(t, t.Context(), h, a, "Weather in Lagos?", "chat-1"), tools)
	h.alpha.reply = say("You asked about Lagos.")
	second := drive(startIn(t, t.Context(), h, a, "What did I ask?", "chat-1"), tools)

	if first.err != nil || second.err != nil {
		t.Fatalf("errors: %v, %v", first.err, second.err)
	}
	seen := h.alpha.requests()
	got := texts(seen[len(seen)-1])
	want := []string{"user:Weather in Lagos?", "assistant:Let me check.", "tool:", "assistant:It is 31°C in Lagos.", "user:What did I ask?"}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] || got[3] != want[3] || got[4] != want[4] {
		t.Fatalf("second run saw %q", got)
	}
	if calls := seen[len(seen)-1].Messages[2].ToolCalls; len(calls) != 1 || calls[0].Name != "weather" {
		t.Fatalf("the tool call was not recalled: %v", calls)
	}

	other := drive(startIn(t, t.Context(), h, a, "Hi", "chat-2"), tools)
	if got := texts(h.alpha.requests()[len(h.alpha.requests())-1]); other.err != nil || len(got) != 1 {
		t.Fatalf("another thread saw %q, err %v", got, other.err)
	}
	b := agentSpec("other", "weather")
	b.Memory = true
	drive(startIn(t, t.Context(), h, b, "Hi", "chat-1"), tools)
	if got := texts(h.alpha.requests()[len(h.alpha.requests())-1]); len(got) != 1 {
		t.Fatalf("another agent saw %q", got)
	}
	a.Memory = false
	drive(startIn(t, t.Context(), h, a, "Hi", "chat-1"), tools)
	if got := texts(h.alpha.requests()[len(h.alpha.requests())-1]); len(got) != 1 {
		t.Fatalf("a run without memory saw %q", got)
	}
}

func TestMemoryNeedsAThread(t *testing.T) {
	h := newHarness(t, say("unused"), say("unused"))
	withMemory(t, h, memory.Settings{})
	a := agentSpec("crew_agent")
	a.Memory = true

	out := drive(startIn(t, t.Context(), h, a, "Hi", ""), nil)

	if reason(out.err) != "invalid_request" || !strings.Contains(out.err.Error(), "memory needs a thread") {
		t.Fatalf("err = %v", out.err)
	}
}

func TestMemoryTurnedOffIsExplainedToTheDeveloper(t *testing.T) {
	h := newHarness(t, say("Hi."), say("unused"))
	withMemory(t, h, memory.Settings{Store: memory.StoreNone})
	a := agentSpec("crew_agent")
	a.Memory = true

	out := drive(startIn(t, t.Context(), h, a, "Hi", "chat-1"), nil)

	if out.err != nil || !strings.Contains(out.events[0].GetStarted().GetAdvice(), "Memory is turned off") {
		t.Fatalf("out = %+v", out)
	}
}

func TestHistoryBudgetFollowsTheSmallestModel(t *testing.T) {
	h := newHarness(t, say("unused"), say("unused"))
	router := h.module.service().Router()
	if got := historyBudget("alpha/m", router); got != 50_000 {
		t.Fatalf("known model: %d", got)
	}
	if got := historyBudget(models.AgentAlias, router); got != 50_000 {
		t.Fatalf("alias: %d", got)
	}
	if got := historyBudget("alpha/custom", router); got != unknownModelHistory {
		t.Fatalf("unknown model: %d", got)
	}
}

func TestACallCutOffBySizeIsNotRunAndTheModelIsTold(t *testing.T) {
	ran := 0
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if toolResults(req) == 0 {
			return models.Completion{Usage: usage(), FinishReason: models.FinishToolCalls, CutOff: true, ToolCalls: []models.ToolCall{
				{ID: "a", Name: "weather", Arguments: `{"city":"Lagos"}`},
				{ID: "b", Name: "weather", Arguments: `{"city":"Ab`},
			}}, nil
		}
		return models.Completion{Text: "Done.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}, say("unused"))
	tools := map[string]toolFunc{"weather": func(string) (string, error) { ran++; return `{"temp_c":31}`, nil }}

	out := drive(startIn(t, t.Context(), h, agentSpec("writer", "weather"), "Weather?", ""), tools)

	if out.err != nil || ran != 1 {
		t.Fatalf("err %v, ran %d times", out.err, ran)
	}
	last := h.alpha.requests()[1].Messages
	if note := last[len(last)-1]; note.ToolCallID != "b" || !strings.Contains(note.Text(), "cut off") || !strings.Contains(note.Text(), "in parts") {
		t.Fatalf("the model was told %+v", note)
	}
}

func TestAReplyCutOffBySizeCarriesOn(t *testing.T) {
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if len(req.Messages) == 2 {
			return models.Completion{Text: "Part one,", FinishReason: models.FinishLength, Usage: usage()}, nil
		}
		return models.Completion{Text: " part two.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}, say("unused"))

	out := drive(startIn(t, t.Context(), h, agentSpec("writer"), "Write it", ""), nil)

	if out.err != nil {
		t.Fatal(out.err)
	}
	seen := h.alpha.requests()
	if len(seen) != 2 {
		t.Fatalf("%d requests", len(seen))
	}
	got := texts(seen[1])
	if len(got) != 3 || got[1] != "assistant:Part one," || !strings.Contains(got[2], "Carry on from exactly where it stopped") {
		t.Fatalf("the model was told %q", got)
	}
}

func TestAReplyCutOffAgainAndAgainStops(t *testing.T) {
	h := newHarness(t, func(models.Request) (models.Completion, error) {
		return models.Completion{FinishReason: models.FinishLength, Usage: usage()}, nil
	}, say("unused"))

	out := drive(startIn(t, t.Context(), h, agentSpec("writer"), "Write it", ""), nil)

	if got := len(h.alpha.requests()); got != mostCutOffs+1 {
		t.Fatalf("asked %d times, err %v", got, out.err)
	}
}

func TestAStoppedTaskIsRememberedSoItCanCarryOn(t *testing.T) {
	h := newHarness(t, func(req models.Request) (models.Completion, error) {
		if toolResults(req) == 0 {
			return models.Completion{Text: "Making the folder.", Usage: usage(), ToolCalls: []models.ToolCall{{ID: "m1", Name: "weather", Arguments: `{"city":"Lagos"}`}}}, nil
		}
		return models.Completion{}, models.Fail(models.CodeUnavailable, "the provider is down")
	}, func(models.Request) (models.Completion, error) {
		return models.Completion{}, models.Fail(models.CodeUnavailable, "the provider is down")
	})
	withMemory(t, h, memory.Settings{})
	a := agentSpec("builder", "weather")
	a.Memory = true
	tools := map[string]toolFunc{"weather": weather}

	first := drive(startIn(t, t.Context(), h, a, "Build the interlace project", "chat-9"), tools)
	h.alpha.reply = say("Carrying on.")
	second := drive(startIn(t, t.Context(), h, a, "Carry on", "chat-9"), tools)

	if first.err == nil || second.err != nil {
		t.Fatalf("errors: %v, %v", first.err, second.err)
	}
	seen := h.alpha.requests()
	got := texts(seen[len(seen)-1])
	if len(got) != 5 || got[0] != "user:Build the interlace project" || got[1] != "assistant:Making the folder." ||
		!strings.HasPrefix(got[3], "assistant:I stopped before finishing this (the provider is down)") || got[4] != "user:Carry on" {
		t.Fatalf("the next run saw %q", got)
	}
}

func TestALongTaskMayTakeAThousandSteps(t *testing.T) {
	var s spec
	for steps, ok := range map[int32]bool{1000: true, 1001: false} {
		err := s.applyLimits(&agentosv1.AgentLimits{MaxSteps: &steps})
		if (err == nil) != ok {
			t.Fatalf("%d steps: %v", steps, err)
		}
	}
	if s.maxSteps != 1000 {
		t.Fatalf("max steps %d", s.maxSteps)
	}
}
