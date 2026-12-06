package models

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost/drivertest"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
)

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func startWithDrivers(t *testing.T) (agentosv1.EngineClient, *syncBuffer) {
	t.Helper()
	dir := t.TempDir()
	driver, err := drivertest.Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "nexalware.toml")
	manifest := fmt.Sprintf(`
[drivers.alpha]
kind = "model"
command = [%[1]q, "alpha: "]

[drivers.beta]
kind = "model"
command = [%[1]q, "beta: "]
`, driver)
	if err := os.WriteFile(config, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	logs := &syncBuffer{}
	k := kernel.New(kernel.Options{
		Files:   kernel.Files{Config: config, Env: filepath.Join(dir, ".env"), Base: map[string]string{}},
		Version: "test",
		Modules: []kernel.Module{NewModule()},
		Log:     slog.New(slog.NewJSONHandler(logs, nil)),
	})
	listener := bufconn.Listen(1 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan error, 1)
	go func() { stopped <- k.RunOn(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		if err := <-stopped; err != nil {
			t.Error(err)
		}
	})
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return agentosv1.NewEngineClient(conn), logs
}

func chat(client agentosv1.EngineClient, model, text string, fallbacks ...string) (*agentosv1.ChatResponse, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return client.Chat(ctx, &agentosv1.ChatRequest{
		Model: model,
		Messages: []*agentosv1.Message{{Role: agentosv1.Role_ROLE_USER,
			Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: text}}}}},
		FallbackModels: &agentosv1.FallbackModels{Models: fallbacks},
	})
}

func driverStatus(t *testing.T, client agentosv1.EngineClient, name string) *agentosv1.DriverStatus {
	t.Helper()
	st, err := client.Status(context.Background(), &agentosv1.StatusRequest{})
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range st.GetDrivers() {
		if d.GetName() == name {
			return d
		}
	}
	t.Fatalf("driver %s not in status", name)
	return nil
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestModelDriverServesFallsBackAndRestarts(t *testing.T) {
	client, logs := startWithDrivers(t)
	eventually(t, "both drivers to serve chat", func() bool {
		a, errA := chat(client, "alpha/echo", "ping")
		b, errB := chat(client, "beta/echo", "ping")
		return errA == nil && errB == nil && a.GetText() == "alpha: ping" && b.GetText() == "beta: ping"
	})

	res, err := chat(client, "nexalware/standard", "hello")
	if err != nil || res.GetModel() != "alpha/echo" || res.GetText() != "alpha: hello" {
		t.Fatalf("tier alias: %v, %v", res, err)
	}

	res, err = chat(client, "alpha/fail", "hello", "beta/echo")
	if err != nil || !res.GetFallback() || res.GetText() != "beta: hello" {
		t.Fatalf("fallback from a failing driver model: %v, %v", res, err)
	}

	if _, err := chat(client, "alpha/echo", "crash"); err == nil {
		t.Fatal("the crashing call succeeded")
	}
	eventually(t, "alpha to be seen down", func() bool {
		return driverStatus(t, client, "alpha").GetState() != "ready"
	})
	res, err = chat(client, "alpha/echo", "while down", "beta/echo")
	if err != nil || res.GetText() != "beta: while down" || !res.GetFallback() {
		t.Fatalf("while alpha restarts: %v, %v", res, err)
	}
	if !strings.Contains(logs.String(), `"to_model":"beta/echo","reason":"not_ready"`) {
		t.Error("alpha was called instead of skipped while it restarted")
	}

	eventually(t, "alpha to be restarted", func() bool {
		st := driverStatus(t, client, "alpha")
		return st.GetState() == "ready" && st.GetRestarts() == 1
	})
	eventually(t, "alpha to serve again", func() bool {
		res, err := chat(client, "alpha/echo", "back")
		return err == nil && res.GetText() == "alpha: back" && !res.GetFallback()
	})
	if st := driverStatus(t, client, "beta"); st.GetState() != "ready" || st.GetRestarts() != 0 || st.GetVersion() != "0.0.1" {
		t.Errorf("beta status = %v", st)
	}
}

func TestUntieredDriverModelsAreListedButNotChosenByTier(t *testing.T) {
	client, _ := startWithDrivers(t)
	eventually(t, "alpha to serve", func() bool {
		_, err := chat(client, "alpha/plain", "ping")
		return err == nil
	})
	list, err := client.ListModels(context.Background(), &agentosv1.ListModelsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	var plain *agentosv1.ModelInfo
	for _, m := range list.GetModels() {
		if m.GetModel() == "alpha/plain" {
			plain = m
		}
	}
	if plain == nil || plain.GetTier() != "" || !plain.GetUsable() || plain.GetKind() != "chat" {
		t.Fatalf("alpha/plain listed as %v", plain)
	}
	for range 5 {
		res, err := chat(client, "nexalware/standard", "hello")
		if err != nil || strings.HasSuffix(res.GetModel(), "/plain") {
			t.Fatalf("tier request answered by %v, %v", res.GetModel(), err)
		}
	}
}

func TestStreamFromADriver(t *testing.T) {
	client, _ := startWithDrivers(t)
	eventually(t, "alpha to serve", func() bool {
		_, err := chat(client, "alpha/echo", "ping")
		return err == nil
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	stream, err := client.StreamChat(ctx, &agentosv1.ChatRequest{
		Model: "alpha/echo",
		Messages: []*agentosv1.Message{{Role: agentosv1.Role_ROLE_USER,
			Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: "one two three"}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	var text strings.Builder
	for {
		ev, err := stream.Recv()
		if err != nil {
			break
		}
		text.WriteString(ev.GetText().GetText())
	}
	if text.String() != "alpha: one two three" {
		t.Errorf("streamed %q", text.String())
	}
}

func TestDriverErrorsMapToEngineCodes(t *testing.T) {
	p := &DriverProvider{driver: driverhost.New(driverhost.Spec{Name: "acme"}, slog.New(slog.DiscardHandler))}
	cases := []struct {
		code       codes.Code
		trailer    metadata.MD
		want       Code
		retryAfter time.Duration
	}{
		{codes.InvalidArgument, nil, CodeRejected, 0},
		{codes.Unauthenticated, nil, CodeAuthFailed, 0},
		{codes.NotFound, nil, CodeUpstreamNotFound, 0},
		{codes.Unimplemented, nil, CodeUpstreamNotFound, 0},
		{codes.ResourceExhausted, metadata.Pairs("retry-after", "7"), CodeRateLimited, 7 * time.Second},
		{codes.ResourceExhausted, metadata.Pairs("retry-after", "soon"), CodeRateLimited, 0},
		{codes.DeadlineExceeded, nil, CodeTimeout, 0},
		{codes.Internal, nil, CodeUnavailable, 0},
	}
	for _, c := range cases {
		e, ok := AsError(p.error(context.Background(), status.Error(c.code, strings.Repeat("x", 400)), c.trailer))
		if !ok || e.Code != c.want || e.RetryAfter != c.retryAfter || e.Provider != "acme" || len(e.Message) > maxDriverMessage {
			t.Errorf("%s: got %+v", c.code, e)
		}
	}
}

func TestDescribedModelsJoinTheCatalogAfterItsOwn(t *testing.T) {
	base := &Catalog{Chat: []ChatModel{{Model: "acme/large", Tier: TierFrontier, ContextWindow: 9, Inputs: []string{"text"}, MinImageSide: 1}}}
	dm := &driverModels{chat: []ChatModel{
		{Model: "acme/large", Tier: TierSmall, ContextWindow: 1, Inputs: []string{"text"}, MinImageSide: 1},
		{Model: "acme/small", Tier: TierSmall, ContextWindow: 1, Inputs: []string{"text"}, MinImageSide: 1},
	}}
	got := base.withDrivers([]*driverModels{dm})
	if len(got.Chat) != 2 || got.Chat[0].Tier != TierFrontier || got.Chat[1].Model != "acme/small" {
		t.Errorf("chat = %+v", got.Chat)
	}
	if len(base.Chat) != 1 {
		t.Error("the file catalog was changed")
	}
}

func TestEmbeddedEngineIsReadyOnlyOnceDriverModelsJoinRouting(t *testing.T) {
	dir := t.TempDir()
	driver, err := drivertest.Build(dir)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(dir, "nexalware.toml")
	if err := os.WriteFile(config, []byte(fmt.Sprintf("[drivers.alpha]\nkind = \"model\"\ncommand = [%q, \"alpha: \"]\n", driver)), 0o600); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		m := NewModule()
		k := kernel.New(kernel.Options{
			Files:   kernel.Files{Config: config, Env: filepath.Join(dir, ".env"), Base: map[string]string{}},
			Modules: []kernel.Module{m},
			Log:     slog.New(slog.DiscardHandler),
		})
		listener := bufconn.Listen(1 << 20)
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan error, 1)
		go func() { done <- k.RunOn(ctx, listener) }()
		deadline := time.Now().Add(15 * time.Second)
		for !k.Settled() {
			if time.Now().After(deadline) {
				t.Fatal("never settled")
			}
			time.Sleep(5 * time.Millisecond)
		}
		res, err := m.Service().Chat(context.Background(), ChatInput{Model: "alpha/echo",
			Messages: []Message{{Role: RoleUser, Parts: []Part{{Text: "now"}}}}, Fallbacks: []string{}})
		cancel()
		<-done
		if err != nil || res.Completion.Text != "alpha: now" {
			t.Fatalf("right after settling: %v, %v", res.Completion.Text, err)
		}
	}
}
