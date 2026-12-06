// Package engine runs the Nexalware AgentOS engine inside a Go program.
package engine

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/agents"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/transport"
)

const inProcessBuffer = 1 << 20

// Module is a feature the engine runs, such as models.
//
// Fields:
//
//	agents: Set by Agents; the agents module is built on the models module given before it.
type Module struct {
	module kernel.Module
	agents bool
}

// Models returns the models module: providers, drivers, routing, fallback and voice.
func Models() Module {
	return Module{module: models.NewModule()}
}

// Agents returns the agents module, agents that call tools in a loop, with the memory module that keeps
// their threads and the action log that records their sensitive actions. It needs Models before it.
func Agents() Module {
	return Module{agents: true}
}

// Options configure an engine; every field is optional.
//
// Fields:
//
//	Config: Path to nexalware.toml; default "nexalware.toml". It may be missing.
//	EnvFile: Path to the .env file; default ".env". It may be missing.
//	Listen: Overrides engine.listen, e.g. "unix:.nexalware/engine.sock".
//	Listener: Serve SDKs on this listener instead of Listen.
//	InProcess: Serve only Client, with no socket.
//	Environment: Variables that win over EnvFile; nil uses the process environment.
//	Modules: The features to run, in start order; nil runs Models and Agents.
//	Logger: Where the engine logs; nil writes JSON to standard error.
//	Version: The version Status reports; default "dev".
type Options struct {
	Config      string
	EnvFile     string
	Listen      string
	Listener    net.Listener
	InProcess   bool
	Environment map[string]string
	Modules     []Module
	Logger      *slog.Logger
	Version     string
}

// Engine is an engine embedded in this program.
type Engine struct {
	kernel   *kernel.Kernel
	listener net.Listener
	inMemory *bufconn.Listener
	client   agentosv1.EngineClient
	conn     *grpc.ClientConn

	mu      sync.Mutex
	started bool
}

// New prepares an engine; nothing starts until Run.
func New(opts Options) (*Engine, error) {
	if opts.InProcess && (opts.Listener != nil || opts.Listen != "") {
		return nil, errors.New("engine: InProcess serves no socket; leave Listen and Listener empty")
	}
	modules := opts.Modules
	if modules == nil {
		modules = []Module{Models(), Agents()}
	}
	seen := map[kernel.Module]bool{}
	list := make([]kernel.Module, 0, len(modules))
	var modelsModule *models.Module
	for _, m := range modules {
		if m.agents {
			if modelsModule == nil {
				return nil, errors.New("engine: Agents needs Models before it in Modules")
			}
			mem, log, box := memory.NewModule(), actions.NewModule(), tools.NewModule()
			seen[mem], seen[log], seen[box] = true, true, true
			list = append(list, mem, log, box)
			m.module = agents.NewModule(modelsModule, mem, log, box)
		}
		if mm, ok := m.module.(*models.Module); ok {
			modelsModule = mm
		}
		if m.module == nil {
			return nil, errors.New("engine: a Module must come from a constructor such as engine.Models()")
		}
		if seen[m.module] {
			return nil, errors.New("engine: the same Module was given twice; call its constructor once per engine")
		}
		seen[m.module] = true
		list = append(list, m.module)
	}
	environment := opts.Environment
	if environment == nil {
		environment = processEnvironment()
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.NewJSONHandler(os.Stderr, nil))
	}

	e := &Engine{listener: opts.Listener, inMemory: bufconn.Listen(inProcessBuffer)}
	if opts.InProcess {
		e.listener = e.inMemory
	}
	k := kernel.Options{
		Files: kernel.Files{
			Config: or(opts.Config, "nexalware.toml"),
			Env:    or(opts.EnvFile, ".env"),
			Listen: opts.Listen,
			Base:   environment,
		},
		Version: or(opts.Version, "dev"),
		Modules: list,
		Log:     logger,
	}
	if !opts.InProcess {
		k.Extra = []net.Listener{e.inMemory}
	}
	e.kernel = kernel.New(k)

	conn, err := grpc.NewClient("passthrough:///in-process",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return e.inMemory.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithPerRPCCredentials(tokenCredentials{kernel: e.kernel}),
		grpc.WithDefaultCallOptions(grpc.WaitForReady(true),
			grpc.MaxCallRecvMsgSize(transport.MaxMessageBytes), grpc.MaxCallSendMsgSize(transport.MaxMessageBytes)),
	)
	if err != nil {
		return nil, err
	}
	e.conn, e.client = conn, agentosv1.NewEngineClient(conn)
	return e, nil
}

// Run starts the engine and serves until ctx ends; an engine runs once.
func (e *Engine) Run(ctx context.Context) error {
	e.mu.Lock()
	if e.started {
		e.mu.Unlock()
		return errors.New("engine: Run was already called; create a new engine")
	}
	e.started = true
	e.mu.Unlock()
	defer e.conn.Close()
	if e.listener != nil {
		return e.kernel.RunOn(ctx, e.listener)
	}
	return e.kernel.Run(ctx)
}

// WaitReady waits until the engine is serving and every driver has finished starting.
func (e *Engine) WaitReady(ctx context.Context) error {
	for !e.kernel.Settled() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(20 * time.Millisecond):
		}
	}
	return nil
}

// Client returns a client that calls the engine in-process; calls wait until Run is serving.
func (e *Engine) Client() agentosv1.EngineClient {
	return e.client
}

// tokenCredentials sends the engine token on in-process calls.
type tokenCredentials struct {
	kernel *kernel.Kernel
}

// GetRequestMetadata returns the authorization header when a token is set.
func (c tokenCredentials) GetRequestMetadata(context.Context, ...string) (map[string]string, error) {
	if token := c.kernel.Token(); token != "" {
		return map[string]string{"authorization": "Bearer " + token}, nil
	}
	return nil, nil
}

// RequireTransportSecurity is false: in-process calls never leave the program.
func (tokenCredentials) RequireTransportSecurity() bool {
	return false
}

// processEnvironment returns the process environment as a map.
func processEnvironment() map[string]string {
	env := map[string]string{}
	for _, entry := range os.Environ() {
		if name, value, ok := strings.Cut(entry, "="); ok {
			env[name] = value
		}
	}
	return env
}

// or returns value unless it is empty, else fallback.
func or(value, fallback string) string {
	if value == "" {
		return fallback
	}
	return value
}
