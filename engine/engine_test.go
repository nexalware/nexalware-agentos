package engine_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"

	"github.com/nexalware/nexalware-agentos/engine"
	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
)

func fakeProvider(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"r1","model":"m","choices":[{"message":{"role":"assistant","content":"hello from fake"},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":3}}`)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func options(t *testing.T, env map[string]string) engine.Options {
	t.Helper()
	dir := t.TempDir()
	config := filepath.Join(dir, "nexalware.toml")
	settings := fmt.Sprintf("[models.providers.fake]\nkind = \"openai_compatible\"\nbase_url = %q\n", fakeProvider(t))
	if err := os.WriteFile(config, []byte(settings), 0o600); err != nil {
		t.Fatal(err)
	}
	if env == nil {
		env = map[string]string{}
	}
	return engine.Options{
		Config:      config,
		EnvFile:     filepath.Join(dir, ".env"),
		Environment: env,
		Logger:      slog.New(slog.DiscardHandler),
		Version:     "test",
	}
}

func run(t *testing.T, e *engine.Engine) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- e.Run(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
}

func ask(client agentosv1.EngineClient) (*agentosv1.ChatResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return client.Chat(ctx, &agentosv1.ChatRequest{
		Model: "fake/m",
		Messages: []*agentosv1.Message{{Role: agentosv1.Role_ROLE_USER,
			Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: "hi"}}}}},
	})
}

func TestInProcessEngineAnswers(t *testing.T) {
	opts := options(t, nil)
	opts.InProcess = true
	e, err := engine.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	run(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := e.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	res, err := ask(e.Client())
	if err != nil || res.GetText() != "hello from fake" {
		t.Fatalf("chat: %v, %v", res, err)
	}
	st, err := e.Client().Status(context.Background(), &agentosv1.StatusRequest{})
	if err != nil || len(st.GetModules()) != 5 || st.GetModules()[0].GetName() != "models" || st.GetModules()[1].GetName() != "memory" ||
		st.GetModules()[2].GetName() != "actions" || st.GetModules()[3].GetName() != "tools" || st.GetModules()[4].GetName() != "agents" ||
		st.GetModules()[4].GetState() != "ready" || st.GetEngineVersion() != "test" {
		t.Errorf("status: %v, %v", st, err)
	}
}

func TestEngineServesASocketAndInProcess(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	opts := options(t, map[string]string{"NEXALWARE_ENGINE_TOKEN": "s3cret"})
	opts.Listener = listener
	e, err := engine.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	run(t, e)
	if res, err := ask(e.Client()); err != nil || res.GetText() != "hello from fake" {
		t.Fatalf("in-process chat with a token set: %v, %v", res, err)
	}
	conn, err := grpc.NewClient(listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := ask(agentosv1.NewEngineClient(conn)); status.Code(err) != codes.Unauthenticated {
		t.Errorf("socket call without the token: %v", err)
	}
}

func TestEngineRefusesMisuse(t *testing.T) {
	opts := options(t, nil)
	opts.InProcess, opts.Listen = true, "unix:x.sock"
	if _, err := engine.New(opts); err == nil {
		t.Error("InProcess with Listen was accepted")
	}
	m := engine.Models()
	opts = options(t, nil)
	opts.Modules = []engine.Module{m, m}
	if _, err := engine.New(opts); err == nil {
		t.Error("the same module twice was accepted")
	}
	opts = options(t, nil)
	opts.Modules = []engine.Module{{}}
	if _, err := engine.New(opts); err == nil {
		t.Error("a zero Module was accepted")
	}

	opts = options(t, nil)
	opts.InProcess = true
	e, err := engine.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	run(t, e)
	if _, err := ask(e.Client()); err != nil {
		t.Fatal(err)
	}
	if err := e.Run(context.Background()); err == nil {
		t.Error("a second Run was accepted")
	}
}

func TestClientFailsWhenTheEngineCannotStart(t *testing.T) {
	opts := options(t, nil)
	opts.InProcess = true
	if err := os.WriteFile(opts.Config, []byte("[nonsense]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := engine.New(opts)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.Run(context.Background()); err == nil {
		t.Fatal("Run accepted an unknown section")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, err = e.Client().Status(ctx, &agentosv1.StatusRequest{})
	if err == nil || status.Code(err) == codes.DeadlineExceeded {
		t.Errorf("a call after a failed start: %v", err)
	}
}
