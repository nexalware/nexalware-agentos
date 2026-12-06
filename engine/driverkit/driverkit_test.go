package driverkit

import (
	"context"
	"errors"
	"io"
	"net"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
)

type fake struct {
	err   error
	ready error
}

func (f *fake) Models(context.Context) (Models, error) {
	return Models{Chat: []ChatModel{{Name: "m", Tier: TierSmall, ContextWindow: 100}}}, nil
}

func (f *fake) Complete(_ context.Context, req Request) (Reply, error) {
	if f.err != nil {
		return Reply{}, f.err
	}
	return Reply{Text: "hi " + req.Messages[0].Text()}, nil
}

func (f *fake) Ready(context.Context) error { return f.ready }

func serve(t *testing.T, d ModelDriver) *grpc.ClientConn {
	t.Helper()
	listener := bufconn.Listen(1 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = Serve(ctx, listener, Info{Name: "fake", Version: "1"}, d)
		close(done)
	}()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Close()
		cancel()
		<-done
	})
	return conn
}

func request(model string) *driverv1.CompleteRequest {
	return &driverv1.CompleteRequest{Model: model, Messages: []*driverv1.Message{{
		Role: driverv1.Role_ROLE_USER, Parts: []*driverv1.Part{{Content: &driverv1.Part_Text{Text: "there"}}},
	}}}
}

func TestHandshakeAndHealth(t *testing.T) {
	f := &fake{}
	conn := serve(t, f)
	client := driverv1.NewDriverServiceClient(conn)
	res, err := client.Handshake(context.Background(), &driverv1.HandshakeRequest{ProtocolVersions: []string{"v1"}})
	if err != nil || res.GetKind() != driverv1.Kind_KIND_MODEL || res.GetName() != "fake" {
		t.Fatalf("handshake: %v, %v", res, err)
	}
	if _, err := client.Handshake(context.Background(), &driverv1.HandshakeRequest{ProtocolVersions: []string{"v9"}}); status.Code(err) != codes.FailedPrecondition {
		t.Errorf("another protocol: %v", err)
	}
	f.ready = Unavailable("loading weights")
	h, err := client.Health(context.Background(), &driverv1.HealthRequest{})
	if err != nil || h.GetReady() || h.GetReason() != "loading weights" {
		t.Errorf("health: %v, %v", h, err)
	}
}

func TestErrorsAreMappedAndRawErrorsHidden(t *testing.T) {
	f := &fake{}
	client := driverv1.NewModelDriverServiceClient(serve(t, f))
	cases := []struct {
		err     error
		code    codes.Code
		message string
		retry   string
	}{
		{Rejected("too long"), codes.InvalidArgument, "too long", ""},
		{AuthFailed("bad key"), codes.Unauthenticated, "bad key", ""},
		{RateLimited(3*time.Second, "slow down"), codes.ResourceExhausted, "slow down", "3"},
		{errors.New("GET https://api.acme/v1?key=secret failed"), codes.Unavailable, "driver call failed", ""},
		{context.DeadlineExceeded, codes.DeadlineExceeded, "the model timed out", ""},
	}
	for _, c := range cases {
		f.err = c.err
		var trailer metadata.MD
		_, err := client.Complete(context.Background(), request("m"), grpc.Trailer(&trailer))
		st := status.Convert(err)
		if st.Code() != c.code || st.Message() != c.message {
			t.Errorf("%v: got %s %q", c.err, st.Code(), st.Message())
		}
		if got := trailer.Get("retry-after"); c.retry != "" && (len(got) != 1 || got[0] != c.retry) {
			t.Errorf("retry-after = %v", got)
		}
	}
	if _, err := client.Complete(context.Background(), request("other")); status.Code(err) != codes.NotFound {
		t.Errorf("unknown model: %v", err)
	}
}

func TestStreamWithoutAStreamerSendsOnePiece(t *testing.T) {
	client := driverv1.NewModelDriverServiceClient(serve(t, &fake{}))
	stream, err := client.StreamComplete(context.Background(), &driverv1.StreamCompleteRequest{Request: request("m")})
	if err != nil {
		t.Fatal(err)
	}
	var events []*driverv1.StreamCompleteResponse
	for {
		ev, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, ev)
	}
	if len(events) != 2 || events[0].GetText() != "hi there" || events[1].GetDone() == nil || events[1].GetDone().GetText() != "" {
		t.Errorf("events = %v", events)
	}
	if events[1].GetDone().GetFinishReason() != driverv1.FinishReason_FINISH_REASON_STOP {
		t.Errorf("finish = %v", events[1].GetDone().GetFinishReason())
	}
}

func TestUnsupportedVoiceIsUnimplemented(t *testing.T) {
	client := driverv1.NewModelDriverServiceClient(serve(t, &fake{}))
	if _, err := client.Transcribe(context.Background(), &driverv1.TranscribeRequest{Model: "m"}); status.Code(err) != codes.Unimplemented {
		t.Errorf("transcribe: %v", err)
	}
}

func TestServeModelsNeedsTheEngine(t *testing.T) {
	t.Setenv(SocketEnv, "")
	if err := ServeModels(context.Background(), Info{}, &fake{}); err == nil {
		t.Error("served without a socket")
	}
}

type tooly struct{}

func (tooly) Tools(context.Context) ([]Tool, error) {
	return []Tool{{Name: "add", Description: "Adds.", Parameters: `{"type":"object"}`, Timeout: 2 * time.Second}}, nil
}

func (tooly) Call(_ context.Context, call Call) (string, error) {
	switch string(call.Arguments) {
	case `{"fail":true}`:
		return "", Failed("cannot add %s", "that")
	case `{"crash":true}`:
		return "", errors.New("secret detail")
	}
	return "sum for " + call.User + " " + call.CallID, nil
}

func TestToolDriversServeTheirTools(t *testing.T) {
	listener := bufconn.Listen(1 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		_ = ServeToolsOn(ctx, listener, Info{Name: "calc", Version: "1"}, tooly{})
		close(done)
	}()
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		conn.Close()
		cancel()
		<-done
	})
	hello, err := driverv1.NewDriverServiceClient(conn).Handshake(t.Context(), &driverv1.HandshakeRequest{ProtocolVersions: []string{"v1"}})
	if err != nil || hello.GetKind() != driverv1.Kind_KIND_TOOL {
		t.Fatalf("handshake = %v, %v", hello, err)
	}
	client := driverv1.NewToolDriverServiceClient(conn)
	listed, err := client.ListTools(t.Context(), &driverv1.ListToolsRequest{})
	if err != nil || len(listed.GetTools()) != 1 || listed.GetTools()[0].GetSecondsPerCall() != 2 {
		t.Fatalf("tools = %v, %v", listed, err)
	}
	for args, want := range map[string]*driverv1.CallToolResponse{
		`{}`:             {Text: "sum for ada c1"},
		`{"fail":true}`:  {Text: "cannot add that", Failed: true},
		`{"crash":true}`: {Text: "add failed", Failed: true},
	} {
		got, err := client.CallTool(t.Context(), &driverv1.CallToolRequest{Tool: "add", ArgumentsJson: args, User: "ada", CallId: "c1"})
		if err != nil || got.GetText() != want.GetText() || got.GetFailed() != want.GetFailed() {
			t.Errorf("%s: %v, %v", args, got, err)
		}
	}
	if _, err := client.CallTool(t.Context(), &driverv1.CallToolRequest{Tool: "nope"}); status.Code(err) != codes.NotFound {
		t.Errorf("unknown tool: %v", err)
	}
}
