package kernel

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"slices"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
	"github.com/nexalware/nexalware-agentos/engine/internal/transport"
)

const stopTimeout = 10 * time.Second

// Options configure a kernel.
//
// Fields:
//
//	Files: Where the settings are.
//	Version: The engine version reported by Status.
//	Modules: The features to run, in start order.
//	Log: Where the engine logs.
//	Extra: Listeners served as well, e.g. an in-memory one for in-process calls.
type Options struct {
	Files   Files
	Version string
	Modules []Module
	Log     *slog.Logger
	Extra   []net.Listener
}

// Kernel runs modules behind the AgentOS protocol.
type Kernel struct {
	opts    Options
	mu      sync.Mutex
	snap    Snapshot
	listen  string
	watched []string
	stamps  map[string]stamp
	started time.Time
	drivers map[string]*driverhost.Driver
	serving bool
}

// New creates a kernel; nothing starts until Run.
func New(opts Options) *Kernel {
	return &Kernel{opts: opts}
}

// Run starts the modules and serves until ctx ends.
func (k *Kernel) Run(ctx context.Context) error {
	return k.run(ctx, nil)
}

// RunOn is Run on a listener the caller opened, e.g. an in-memory one in tests.
func (k *Kernel) RunOn(ctx context.Context, listener net.Listener) error {
	return k.run(ctx, listener)
}

// run boots the modules and serves on listener, or on the configured address when nil.
func (k *Kernel) run(ctx context.Context, listener net.Listener) error {
	snap, err := ReadSettings(k.opts.Files, k.opts.Modules)
	if err != nil {
		return err
	}
	for _, note := range snap.Renamed {
		k.opts.Log.Info(note)
	}
	if err := k.checkDriverKinds(snap); err != nil {
		return err
	}
	k.mu.Lock()
	k.snap, k.listen, k.started = snap, snap.Listen, time.Now()
	if listener != nil {
		k.listen = listener.Addr().Network() + ":" + listener.Addr().String()
	}
	k.mu.Unlock()
	k.mu.Lock()
	k.syncDrivers(snap.Drivers)
	k.mu.Unlock()
	defer k.stopDrivers()
	var running []Module
	for _, m := range k.opts.Modules {
		if err := m.Start(ctx, k.env(m, snap)); err != nil {
			k.stop(running)
			return fmt.Errorf("module %s did not start: %w", m.Name(), err)
		}
		running = append(running, m)
	}
	defer k.stop(running)
	k.stamps = k.snapshotStamps()

	server, err := k.server()
	if err != nil {
		return err
	}
	if listener == nil {
		if listener, err = transport.Listen(snap.Listen); err != nil {
			return err
		}
	}
	return k.serve(ctx, server, append([]net.Listener{listener}, k.opts.Extra...))
}

// serve answers calls on every listener until ctx ends.
func (k *Kernel) serve(ctx context.Context, server *grpc.Server, listeners []net.Listener) error {
	go func() {
		<-ctx.Done()
		server.GracefulStop()
	}()
	names := make([]string, len(k.opts.Modules))
	for i, m := range k.opts.Modules {
		names[i] = m.Name()
	}
	k.opts.Log.Info("engine started", "version", k.opts.Version, "listen", k.listen, "modules", names)
	errs := make(chan error, len(listeners))
	for _, l := range listeners {
		go func() { errs <- server.Serve(l) }()
	}
	k.mu.Lock()
	k.serving = true
	k.mu.Unlock()
	defer func() {
		k.mu.Lock()
		k.serving = false
		k.mu.Unlock()
	}()
	var first error
	for range listeners {
		if err := <-errs; err != nil && !errors.Is(err, grpc.ErrServerStopped) && first == nil {
			first = err
			server.Stop()
		}
	}
	if first != nil {
		return first
	}
	k.opts.Log.Info("engine stopped")
	return nil
}

// Settled reports whether the engine is serving, no driver is starting and every module has settled.
func (k *Kernel) Settled() bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.serving {
		return false
	}
	for _, d := range k.drivers {
		if d.Status().State == driverhost.Starting {
			return false
		}
	}
	for _, m := range k.opts.Modules {
		if s, ok := m.(Settler); ok && !s.Settled() {
			return false
		}
	}
	return true
}

// Token returns the engine token in force, or "" before the engine has read its settings.
func (k *Kernel) Token() string {
	k.mu.Lock()
	defer k.mu.Unlock()
	return k.snap.Token
}

// server builds the gRPC server with the engine token, reloads and every module's methods.
func (k *Kernel) server() (*grpc.Server, error) {
	authUnary, authStream := transport.TokenAuth(k.snap.Token)
	reloadUnary := func(ctx context.Context, req any, _ *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		k.Check()
		return next(ctx, req)
	}
	reloadStream := func(srv any, ss grpc.ServerStream, _ *grpc.StreamServerInfo, next grpc.StreamHandler) error {
		k.Check()
		return next(srv, ss)
	}
	server := grpc.NewServer(
		grpc.MaxRecvMsgSize(transport.MaxMessageBytes),
		grpc.ChainUnaryInterceptor(authUnary, reloadUnary),
		grpc.ChainStreamInterceptor(authStream, reloadStream),
	)
	r := NewRegistrar()
	r.module = "kernel"
	r.Engine(&core{kernel: k}, "Hello", "Status")
	for _, m := range k.opts.Modules {
		r.module = m.Name()
		m.Register(r)
	}
	if err := r.Register(server); err != nil {
		return nil, err
	}
	return server, nil
}

// Check reloads the settings when a watched file changed.
func (k *Kernel) Check() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if !k.changed() {
		return
	}
	snap, err := ReadSettings(k.opts.Files, k.opts.Modules)
	if err != nil {
		k.stamps = k.snapshotStamps()
		k.opts.Log.Warn("configuration not reloaded; keeping the last working one", "error", err.Error())
		return
	}
	if err := k.checkDriverKinds(snap); err != nil {
		k.stamps = k.snapshotStamps()
		k.opts.Log.Warn("configuration not reloaded; keeping the last working one", "error", err.Error())
		return
	}
	if snap.Listen != k.snap.Listen || snap.Token != k.snap.Token {
		k.opts.Log.Warn("engine.listen or the engine token changed; apply it with: nexalware agentos engine restart")
		snap.Listen, snap.Token = k.snap.Listen, k.snap.Token
	}
	for _, note := range snap.Renamed {
		k.opts.Log.Info(note)
	}
	k.watched = nil
	k.syncDrivers(snap.Drivers)
	for _, m := range k.opts.Modules {
		if err := m.Reload(k.env(m, snap)); err != nil {
			k.opts.Log.Warn("module kept its last working settings", "module", m.Name(), "error", err.Error())
		}
	}
	k.snap = snap
	k.stamps = k.snapshotStamps()
	k.opts.Log.Info("configuration reloaded")
}

// env builds what a module receives on Start and Reload.
func (k *Kernel) env(m Module, snap Snapshot) Env {
	env := Env{
		Settings: snap.Section(m.Name()),
		Getenv:   snap.Getenv,
		Log:      k.opts.Log.With("module", m.Name()),
		Watch: func(path string) {
			if path != "" && !slices.Contains(k.watched, path) {
				k.watched = append(k.watched, path)
			}
		},
	}
	if user, ok := m.(DriverUser); ok {
		for _, spec := range snap.Drivers {
			if slices.Contains(user.DriverKinds(), spec.Kind) {
				env.Drivers = append(env.Drivers, k.drivers[spec.Name])
			}
		}
	}
	return env
}

// checkDriverKinds refuses a driver whose kind no module serves.
func (k *Kernel) checkDriverKinds(snap Snapshot) error {
	for _, spec := range snap.Drivers {
		served := slices.ContainsFunc(k.opts.Modules, func(m Module) bool {
			user, ok := m.(DriverUser)
			return ok && slices.Contains(user.DriverKinds(), spec.Kind)
		})
		if !served {
			return fmt.Errorf("drivers.%s: no module of this engine serves %q drivers", spec.Name, spec.Kind)
		}
	}
	return nil
}

// syncDrivers starts new or changed drivers and stops removed ones; the caller holds k.mu.
func (k *Kernel) syncDrivers(specs []driverhost.Spec) {
	next := make(map[string]*driverhost.Driver, len(specs))
	for _, spec := range specs {
		old := k.drivers[spec.Name]
		if old != nil && old.Fingerprint() == spec.Fingerprint() && old.Status().State != driverhost.Failed {
			next[spec.Name] = old
			delete(k.drivers, spec.Name)
			continue
		}
		d := driverhost.New(spec, k.opts.Log)
		d.Start()
		next[spec.Name] = d
	}
	for _, old := range k.drivers {
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
			defer cancel()
			if err := old.Stop(ctx); err != nil {
				k.opts.Log.Warn("driver did not stop cleanly", "driver", old.Name(), "error", err.Error())
			}
		}()
	}
	k.drivers = next
}

// stopDrivers stops every driver, each within a time limit, after the modules have stopped.
func (k *Kernel) stopDrivers() {
	k.mu.Lock()
	drivers := k.drivers
	k.drivers = nil
	k.mu.Unlock()
	var wg sync.WaitGroup
	for _, d := range drivers {
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
			defer cancel()
			if err := d.Stop(ctx); err != nil {
				k.opts.Log.Warn("driver did not stop cleanly", "driver", d.Name(), "error", err.Error())
			}
		})
	}
	wg.Wait()
}

// stop stops modules in reverse start order, each within a time limit.
func (k *Kernel) stop(running []Module) {
	for _, m := range slices.Backward(running) {
		ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
		if err := m.Stop(ctx); err != nil {
			k.opts.Log.Warn("module did not stop cleanly", "module", m.Name(), "error", err.Error())
		}
		cancel()
	}
}

// stamp identifies a version of a file.
type stamp struct {
	modified time.Time
	size     int64
	exists   bool
}

// snapshotStamps records the watched files' current versions.
func (k *Kernel) snapshotStamps() map[string]stamp {
	paths := append([]string{k.opts.Files.Env, k.opts.Files.Config}, k.watched...)
	stamps := make(map[string]stamp, len(paths))
	for _, path := range paths {
		stamps[path] = stampOf(path)
	}
	return stamps
}

// changed reports whether any watched file differs from its snapshot.
func (k *Kernel) changed() bool {
	for path, before := range k.stamps {
		if stampOf(path) != before {
			return true
		}
	}
	return false
}

// stampOf reads a file's modification time and size.
func stampOf(path string) stamp {
	info, err := os.Stat(path)
	if err != nil {
		return stamp{}
	}
	return stamp{modified: info.ModTime(), size: info.Size(), exists: true}
}

// core serves the kernel's own methods: the protocol handshake and the engine's status.
type core struct {
	agentosv1.UnimplementedEngineServer
	kernel *Kernel
}

// Hello agrees on a protocol version.
func (c *core) Hello(_ context.Context, req *agentosv1.HelloRequest) (*agentosv1.HelloResponse, error) {
	if !slices.Contains(req.GetProtocolVersions(), transport.ProtocolVersion) {
		return nil, transport.Error(codes.FailedPrecondition, "protocol_mismatch",
			"this engine speaks protocol "+transport.ProtocolVersion+"; upgrade the SDK or the engine")
	}
	return &agentosv1.HelloResponse{EngineVersion: c.kernel.opts.Version, ProtocolVersion: transport.ProtocolVersion}, nil
}

// Status reports the engine's version, address and each module's health.
func (c *core) Status(context.Context, *agentosv1.StatusRequest) (*agentosv1.StatusResponse, error) {
	k := c.kernel
	res := &agentosv1.StatusResponse{
		EngineVersion: k.opts.Version,
		Listen:        k.listen,
		StartedAtUnix: k.started.Unix(),
		Pid:           int64(os.Getpid()),
	}
	for _, m := range k.opts.Modules {
		st := m.Health()
		res.Modules = append(res.Modules, &agentosv1.ModuleStatus{Name: m.Name(), State: string(st.State), Reason: st.Reason})
		if filler, ok := m.(StatusFiller); ok {
			filler.FillStatus(res)
		}
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, spec := range k.snap.Drivers {
		d := k.drivers[spec.Name]
		if d == nil {
			continue
		}
		st := d.Status()
		res.Drivers = append(res.Drivers, &agentosv1.DriverStatus{
			Name: d.Name(), Kind: d.Kind(), State: string(st.State), Reason: st.Reason,
			Version: st.Version, Restarts: st.Restarts,
		})
	}
	return res, nil
}
