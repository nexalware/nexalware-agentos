package kernel

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
)

type greeterSettings struct {
	Greeting string `toml:"greeting"`
}

type greeter struct {
	agentosv1.UnimplementedEngineServer
	name     string
	failWith error
	events   *[]string
	mu       sync.Mutex
	greeting string
	key      string
}

func (g *greeter) Name() string  { return g.name }
func (g *greeter) Settings() any { return &greeterSettings{} }

func (g *greeter) Start(_ context.Context, env Env) error {
	*g.events = append(*g.events, "start "+g.name)
	if g.failWith != nil {
		return g.failWith
	}
	return g.Reload(env)
}

func (g *greeter) Reload(env Env) error {
	s := env.Settings.(*greeterSettings)
	if s.Greeting == "refuse" {
		return errors.New("greeting refused")
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	g.greeting, g.key = s.Greeting, env.Getenv("GREETER_KEY")
	return nil
}

func (g *greeter) Register(r *Registrar) { r.Engine(g, "ListModels") }

func (g *greeter) Health() Health { return Health{State: Degraded, Reason: "just testing"} }

func (g *greeter) Stop(context.Context) error {
	*g.events = append(*g.events, "stop "+g.name)
	return nil
}

func (g *greeter) ListModels(context.Context, *agentosv1.ListModelsRequest) (*agentosv1.ListModelsResponse, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return &agentosv1.ListModelsResponse{Models: []*agentosv1.ModelInfo{{Model: g.greeting + "/" + g.key}}}, nil
}

type project struct {
	dir    string
	config string
	env    string
}

func newProject(t *testing.T, config, env string) project {
	t.Helper()
	dir := t.TempDir()
	p := project{dir: dir, config: filepath.Join(dir, "nexalware.toml"), env: filepath.Join(dir, ".env")}
	p.write(t, p.config, config)
	p.write(t, p.env, env)
	return p
}

func (p project) write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	later := time.Now().Add(time.Duration(len(content)+1) * time.Second)
	os.Chtimes(path, later, later)
}

func (p project) files(base map[string]string) Files {
	return Files{Config: p.config, Env: p.env, Base: base}
}

func boot(t *testing.T, files Files, modules ...Module) (agentosv1.EngineClient, *Kernel) {
	t.Helper()
	k := New(Options{Files: files, Version: "test", Modules: modules, Log: slog.New(slog.DiscardHandler)})
	listener := bufconn.Listen(1 << 20)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- k.RunOn(ctx, listener) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("run: %v", err)
		}
	})
	conn, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(context.Context, string) (net.Conn, error) { return listener.Dial() }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return agentosv1.NewEngineClient(conn), k
}

func nexalwareCode(t *testing.T, err error) (codes.Code, string) {
	t.Helper()
	st, _ := status.FromError(err)
	for _, d := range st.Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return st.Code(), info.GetReason()
		}
	}
	return st.Code(), ""
}

func greeting(t *testing.T, client agentosv1.EngineClient) string {
	t.Helper()
	res, err := client.ListModels(context.Background(), &agentosv1.ListModelsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	return res.GetModels()[0].GetModel()
}

func TestModulesGetTheirSectionAndStopInReverse(t *testing.T) {
	var events []string
	p := newProject(t, "[engine]\n\n[first]\ngreeting = \"hello\"\n", "GREETER_KEY=from-env-file\n")
	first := &greeter{name: "first", events: &events}
	second := &greeter{name: "second", events: &events}
	k := New(Options{Files: p.files(nil), Modules: []Module{first, second}, Log: slog.New(slog.DiscardHandler)})
	err := k.RunOn(context.Background(), bufconn.Listen(1<<10))
	if err == nil || !strings.Contains(err.Error(), "both serve ListModels") {
		t.Fatalf("two modules serving one method: err = %v", err)
	}
	if strings.Join(events, ",") != "start first,start second,stop second,stop first" {
		t.Fatalf("events = %v", events)
	}
	if first.greeting != "hello" || first.key != "from-env-file" || second.greeting != "" {
		t.Fatalf("first=%q/%q second=%q", first.greeting, first.key, second.greeting)
	}
}

func TestAModuleThatFailsToStartStopsTheEngine(t *testing.T) {
	var events []string
	p := newProject(t, "", "")
	ok := &greeter{name: "ok", events: &events}
	broken := &greeter{name: "broken", events: &events, failWith: errors.New("no disk")}
	k := New(Options{Files: p.files(nil), Modules: []Module{ok, broken}, Log: slog.New(slog.DiscardHandler)})
	err := k.RunOn(context.Background(), bufconn.Listen(1<<10))
	if err == nil || err.Error() != "module broken did not start: no disk" {
		t.Fatalf("err = %v", err)
	}
	if strings.Join(events, ",") != "start ok,start broken,stop ok" {
		t.Fatalf("events = %v", events)
	}
}

func TestUnknownSettingsAreRefused(t *testing.T) {
	cases := map[string]string{
		"unknown section":   "[agents]\nmax_steps = 3\n",
		"misspelt setting":  "[greeter]\ngreting = \"hi\"\n",
		"unknown engine":    "[engine]\nlisten_on = \"x\"\n",
		"open port no auth": "[engine]\nlisten = \"tcp:0.0.0.0:7233\"\n",
		"bad listen":        "[engine]\nlisten = \"http://x\"\n",
	}
	for name, config := range cases {
		p := newProject(t, config, "")
		if _, err := ReadSettings(p.files(nil), []Module{&greeter{name: "greeter"}}); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	p := newProject(t, "[greeter]\ngreting = \"hi\"\n", "")
	_, err := ReadSettings(p.files(nil), []Module{&greeter{name: "greeter"}})
	if !strings.Contains(err.Error(), "greting") {
		t.Errorf("error does not name the setting: %v", err)
	}
}

func TestListenAndTokenSettings(t *testing.T) {
	p := newProject(t, "", "")
	snap, err := ReadSettings(p.files(nil), nil)
	if err != nil || snap.Listen != DefaultListen || snap.Token != "" {
		t.Fatalf("defaults: %+v %v", snap, err)
	}
	p = newProject(t, "[engine]\nlisten = \"tcp:0.0.0.0:7233\"\ntoken_env = \"MY_TOKEN\"\n", "MY_TOKEN=t0k\n")
	snap, err = ReadSettings(p.files(nil), nil)
	if err != nil || snap.Token != "t0k" {
		t.Fatalf("token from env file: %+v %v", snap, err)
	}
	files := p.files(map[string]string{"MY_TOKEN": "from-environment"})
	files.Listen = "tcp:127.0.0.1:9"
	snap, err = ReadSettings(files, nil)
	if err != nil || snap.Token != "from-environment" || snap.Listen != "tcp:127.0.0.1:9" {
		t.Fatalf("overrides: %+v %v", snap, err)
	}
}

func TestChangedSettingsReachModulesWithoutRestart(t *testing.T) {
	var events []string
	p := newProject(t, "[greeter]\ngreeting = \"hello\"\n", "GREETER_KEY=a\n")
	client, _ := boot(t, p.files(map[string]string{}), &greeter{name: "greeter", events: &events})
	if got := greeting(t, client); got != "hello/a" {
		t.Fatalf("first = %s", got)
	}

	p.write(t, p.env, "GREETER_KEY=b\n")
	if got := greeting(t, client); got != "hello/b" {
		t.Fatalf("after .env change = %s", got)
	}
	p.write(t, p.config, "[greeter]\ngreeting = \"refuse\"\n")
	if got := greeting(t, client); got != "hello/b" {
		t.Fatalf("a refused reload changed the module: %s", got)
	}
	p.write(t, p.config, "[greeter]\ngreeting = \"half typed\n")
	if got := greeting(t, client); got != "hello/b" {
		t.Fatalf("a broken file changed the module: %s", got)
	}
	p.write(t, p.config, "[greeter]\ngreeting = \"hi\"\n")
	if got := greeting(t, client); got != "hi/b" {
		t.Fatalf("after fixing the file = %s", got)
	}
}

func TestEnvironmentWinsOverEnvFile(t *testing.T) {
	p := newProject(t, "[greeter]\ngreeting = \"hello\"\n", "GREETER_KEY=file\n")
	client, _ := boot(t, p.files(map[string]string{"GREETER_KEY": "process"}), &greeter{name: "greeter", events: new([]string)})
	if got := greeting(t, client); got != "hello/process" {
		t.Fatalf("got %s", got)
	}
}

func TestHelloStatusAndUnclaimedMethods(t *testing.T) {
	p := newProject(t, "", "")
	client, _ := boot(t, p.files(nil), &greeter{name: "greeter", events: new([]string)})

	res, err := client.Hello(context.Background(), &agentosv1.HelloRequest{ProtocolVersions: []string{"v1"}})
	if err != nil || res.GetProtocolVersion() != "v1" || res.GetEngineVersion() != "test" {
		t.Fatalf("hello: %v %v", res, err)
	}
	_, err = client.Hello(context.Background(), &agentosv1.HelloRequest{ProtocolVersions: []string{"v9"}})
	if code, reason := nexalwareCode(t, err); code != codes.FailedPrecondition || reason != "protocol_mismatch" {
		t.Fatalf("mismatch: %v %s", code, reason)
	}
	st, err := client.Status(context.Background(), &agentosv1.StatusRequest{})
	if err != nil || len(st.GetModules()) != 1 || st.GetModules()[0].GetState() != "degraded" ||
		st.GetModules()[0].GetReason() != "just testing" || st.GetListen() != "bufconn:bufconn" {
		t.Fatalf("status: %v %v", st, err)
	}
	_, err = client.Chat(context.Background(), &agentosv1.ChatRequest{})
	if code, _ := nexalwareCode(t, err); code != codes.Unimplemented {
		t.Fatalf("unclaimed method: %v", err)
	}
}

func TestTokenIsRequiredWhenSet(t *testing.T) {
	p := newProject(t, "", "NEXALWARE_ENGINE_TOKEN=s3cret\n")
	client, _ := boot(t, p.files(map[string]string{}), &greeter{name: "greeter", events: new([]string)})

	_, err := client.Status(context.Background(), &agentosv1.StatusRequest{})
	if code, reason := nexalwareCode(t, err); code != codes.Unauthenticated || reason != "unauthorized" {
		t.Fatalf("without token: %v", err)
	}
	ctx := metadata.AppendToOutgoingContext(context.Background(), "authorization", "Bearer s3cret")
	if _, err := client.Status(ctx, &agentosv1.StatusRequest{}); err != nil {
		t.Fatalf("with token: %v", err)
	}
}

func TestRegistrarRefusesUnknownMethods(t *testing.T) {
	r := NewRegistrar()
	r.module = "typo"
	r.Engine(agentosv1.UnimplementedEngineServer{}, "Chatt")
	if err := r.Register(grpc.NewServer()); err == nil || !strings.Contains(err.Error(), "unknown method Chatt") {
		t.Fatalf("err = %v", err)
	}
}
