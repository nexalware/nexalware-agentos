package models

import (
	"context"
	"io"
	"iter"
	"log/slog"
	"net"
	"strings"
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
)

type echo struct{}

func (echo) Name() string { return "echo" }

func (echo) Complete(_ context.Context, req Request) (Completion, error) {
	return Completion{Text: req.Messages[len(req.Messages)-1].Text(), FinishReason: FinishStop,
		Usage: Usage{InputTokens: 4, OutputTokens: 2}}, nil
}

func (echo) Stream(_ context.Context, req Request) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		for _, word := range strings.Fields(req.Messages[len(req.Messages)-1].Text()) {
			if !yield(Event{Text: word + " "}, nil) {
				return
			}
		}
		yield(Event{End: &Completion{FinishReason: FinishStop}}, nil)
	}
}

func startRPC(t *testing.T) agentosv1.EngineClient {
	t.Helper()
	log := slog.New(slog.DiscardHandler)
	catalog := &Catalog{Chat: []ChatModel{
		{Model: "echo/one", Tier: TierSmall, ContextWindow: 10_000, Inputs: []string{"text", "image"}, MinImageSide: 1},
		{Model: "absent/two", Tier: TierSmall, ContextWindow: 10_000, Inputs: []string{"text"}, MinImageSide: 1},
	}}
	router := NewRouter([]Provider{echo{}}, catalog, nil, log)
	runner := NewRunner(NewHealth(5, time.Second, nil, log), 5*time.Second, 0, log)
	m := &Module{service: NewService(router, runner, time.Minute, log)}

	listener := bufconn.Listen(1 << 20)
	srv := grpc.NewServer()
	r := kernel.NewRegistrar()
	m.Register(r)
	if err := r.Register(srv); err != nil {
		t.Fatal(err)
	}
	go srv.Serve(listener)
	t.Cleanup(srv.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return agentosv1.NewEngineClient(conn)
}

func text(s string) []*agentosv1.ContentPart {
	return []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: s}}}
}

func ask(model, prompt string) *agentosv1.ChatRequest {
	return &agentosv1.ChatRequest{Model: model, Messages: []*agentosv1.Message{{Role: agentosv1.Role_ROLE_USER, Content: text(prompt)}}}
}

func nexalwareCode(t *testing.T, err error) (codes.Code, string) {
	t.Helper()
	st, ok := status.FromError(err)
	if !ok {
		t.Fatalf("not a status: %v", err)
	}
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return st.Code(), info.GetReason()
		}
	}
	return st.Code(), ""
}

func TestChatAndListModels(t *testing.T) {
	client := startRPC(t)

	res, err := client.Chat(context.Background(), ask("nexalware/small", "hello there"))
	if err != nil || res.GetText() != "hello there" || res.GetModel() != "echo/one" || res.GetUsage().GetOutputTokens() != 2 {
		t.Fatalf("res=%v err=%v", res, err)
	}
	list, err := client.ListModels(context.Background(), &agentosv1.ListModelsRequest{})
	if err != nil || len(list.GetModels()) != 2 || !list.GetModels()[0].GetUsable() || list.GetModels()[1].GetUsable() {
		t.Fatalf("list=%v err=%v", list, err)
	}
}

func TestStreamChatSendsStartedTextCompleted(t *testing.T) {
	client := startRPC(t)

	events, err := client.StreamChat(context.Background(), ask("echo/one", "one two three"))
	if err != nil {
		t.Fatal(err)
	}
	var kinds []string
	var reply strings.Builder
	for {
		event, err := events.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		switch e := event.GetEvent().(type) {
		case *agentosv1.ChatEvent_Started:
			kinds = append(kinds, "started")
		case *agentosv1.ChatEvent_Text:
			reply.WriteString(e.Text.GetText())
		case *agentosv1.ChatEvent_Completed:
			kinds = append(kinds, "completed")
		}
	}
	if strings.Join(kinds, ",") != "started,completed" || reply.String() != "one two three " {
		t.Fatalf("kinds=%v reply=%q", kinds, reply.String())
	}
}

func TestErrorsCarryNexalwareCodes(t *testing.T) {
	client := startRPC(t)
	tiny := &agentosv1.ChatRequest{Model: "echo/one", Messages: []*agentosv1.Message{{Role: agentosv1.Role_ROLE_SYSTEM,
		Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Image{Image: &agentosv1.Image{MediaType: "image/png", Data: []byte("nope")}}}}}}}

	cases := map[string]struct {
		req    *agentosv1.ChatRequest
		code   codes.Code
		reason string
	}{
		"unknown provider": {ask("nobody/x", "hi"), codes.NotFound, "model_not_found"},
		"unknown alias":    {ask("nexalware/genius", "hi"), codes.NotFound, "model_not_found"},
		"no model":         {ask("", "hi"), codes.InvalidArgument, "invalid_request"},
		"fake image":       {tiny, codes.InvalidArgument, "invalid_request"},
	}
	for name, tc := range cases {
		_, err := client.Chat(context.Background(), tc.req)
		if code, reason := nexalwareCode(t, err); code != tc.code || reason != tc.reason {
			t.Errorf("%s: code=%v reason=%s", name, code, reason)
		}
	}
	_, err := client.Transcribe(context.Background(), &agentosv1.TranscribeRequest{MediaType: "audio/wav", Audio: []byte("nope")})
	if code, reason := nexalwareCode(t, err); code != codes.InvalidArgument || reason != "invalid_request" {
		t.Errorf("transcribe: code=%v reason=%s", code, reason)
	}
}
