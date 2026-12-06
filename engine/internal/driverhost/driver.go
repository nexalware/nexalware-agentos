// Package driverhost starts drivers and restarts them when they stop.
package driverhost

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
)

// Protocol and environment names shared with drivers.
const (
	ProtocolVersion = "v1"
	SocketEnv       = "NEXALWARE_DRIVER_SOCKET"
	KindModel       = "model"
	KindTool        = "tool"
	maxMessageBytes = 64 << 20
	maxLabel        = 128
)

// Kinds lists the driver kinds this engine runs.
var Kinds = []string{KindModel, KindTool}

// Supervision timings; tests shorten them.
var (
	startTimeout   = 10 * time.Second
	callTimeout    = 2 * time.Second
	healthEvery    = 5 * time.Second
	healthFailures = 3
	stopGrace      = 5 * time.Second
	stableAfter    = 60 * time.Second
	restartDelays  = []time.Duration{time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second,
		16 * time.Second, 32 * time.Second, 60 * time.Second}
)

// Spec is one driver from the manifest, with its secrets already read.
//
// Fields:
//
//	Name: The driver's name in nexalware.toml; models it serves are called "<name>/<model>".
//	Kind: What it provides, e.g. "model".
//	Command: The program and its arguments; the program path is absolute or found on PATH.
//	Dir: The directory it runs in.
//	Secrets: The variables it receives, by name; nothing else from the engine's environment is passed.
//	Missing: Secrets the manifest lists that are not set.
type Spec struct {
	Name    string
	Kind    string
	Command []string
	Dir     string
	Secrets map[string]string
	Missing []string
}

// Fingerprint identifies the spec, secrets included, as a hash.
func (s Spec) Fingerprint() string {
	h := sha256.New()
	fmt.Fprintf(h, "%q %q %q %q\n", s.Name, s.Kind, s.Command, s.Dir)
	names := make([]string, 0, len(s.Secrets))
	for name := range s.Secrets {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		fmt.Fprintf(h, "%q=%q\n", name, s.Secrets[name])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// State is a driver's condition.
type State string

// Driver states.
const (
	Starting   State = "starting"
	Ready      State = "ready"
	Restarting State = "restarting"
	Failed     State = "failed"
)

// Status is a driver's condition with its details.
//
// Fields:
//
//	Reason: Why it is not ready; empty when ready.
//	Version: The version it reported in its handshake.
//	Restarts: How many times it was restarted.
type Status struct {
	State    State
	Reason   string
	Version  string
	Restarts int64
}

// errFatal marks a failure that a restart cannot fix, such as a protocol mismatch.
var errFatal = errors.New("fatal")

// Driver is one supervised driver program.
type Driver struct {
	spec        Spec
	fingerprint string
	log         *slog.Logger
	cancel      context.CancelFunc
	done        chan struct{}

	mu       sync.Mutex
	status   Status
	conn     *grpc.ClientConn
	watchers map[chan struct{}]struct{}
}

// New creates a driver; nothing runs until Start.
func New(spec Spec, log *slog.Logger) *Driver {
	return &Driver{
		spec:        spec,
		fingerprint: spec.Fingerprint(),
		log:         log.With("driver", spec.Name),
		status:      Status{State: Starting},
		watchers:    map[chan struct{}]struct{}{},
		done:        make(chan struct{}),
	}
}

// Name returns the driver's name in nexalware.toml.
func (d *Driver) Name() string {
	return d.spec.Name
}

// Kind returns what the driver provides.
func (d *Driver) Kind() string {
	return d.spec.Kind
}

// Fingerprint identifies the spec the driver was created from.
func (d *Driver) Fingerprint() string {
	return d.fingerprint
}

// Status returns the driver's current condition.
func (d *Driver) Status() Status {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.status
}

// Conn returns the connection to the running driver, or nil while it is not ready.
func (d *Driver) Conn() grpc.ClientConnInterface {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.status.State != Ready || d.conn == nil {
		return nil
	}
	return d.conn
}

// Watch returns a channel signalled on each state change, and a function to stop it.
func (d *Driver) Watch() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	d.mu.Lock()
	d.watchers[ch] = struct{}{}
	d.mu.Unlock()
	return ch, func() {
		d.mu.Lock()
		delete(d.watchers, ch)
		d.mu.Unlock()
	}
}

// Start runs and supervises the driver in the background until Stop.
func (d *Driver) Start() {
	ctx, cancel := context.WithCancel(context.Background())
	d.cancel = cancel
	if len(d.spec.Missing) > 0 {
		d.log.Warn("driver secrets are not set; it starts without them", "secrets", d.spec.Missing)
	}
	go func() {
		defer close(d.done)
		d.supervise(ctx)
	}()
}

// Stop ends the driver: it closes its input, asks it to exit, and kills it after a grace period.
func (d *Driver) Stop(ctx context.Context) error {
	if d.cancel == nil {
		return nil
	}
	d.cancel()
	select {
	case <-d.done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("driver %s did not stop in time", d.spec.Name)
	}
}

// supervise runs the driver and restarts it with growing delays until stopped.
func (d *Driver) supervise(ctx context.Context) {
	failures := 0
	for {
		readyAt, err := d.runOnce(ctx)
		if ctx.Err() != nil {
			d.setState(Status{State: Failed, Reason: "stopped"}, false)
			return
		}
		if errors.Is(err, errFatal) {
			d.setState(Status{State: Failed, Reason: err.Error()}, false)
			d.log.Error("driver stopped and will not be restarted; fix it and save nexalware.toml to retry",
				"reason", reasonText(err))
			return
		}
		if !readyAt.IsZero() && time.Since(readyAt) >= stableAfter {
			failures = 0
		}
		delay := restartDelays[min(failures, len(restartDelays)-1)]
		wasReady := !readyAt.IsZero()
		if wasReady || failures == 0 {
			d.log.Warn("driver stopped; its models are skipped until it is back",
				"reason", reasonText(err), "restart_in_seconds", delay.Seconds())
		}
		failures++
		d.setState(Status{State: Restarting, Reason: reasonText(err)}, false)
		select {
		case <-ctx.Done():
			d.setState(Status{State: Failed, Reason: "stopped"}, false)
			return
		case <-time.After(delay):
		}
		d.mu.Lock()
		d.status.Restarts++
		d.mu.Unlock()
	}
}

// runOnce runs the driver once and returns when it became ready, if it did.
func (d *Driver) runOnce(ctx context.Context) (time.Time, error) {
	dir, err := os.MkdirTemp("", "nxd-")
	if err != nil {
		return time.Time{}, fmt.Errorf("cannot create the driver's socket directory: %w", err)
	}
	defer os.RemoveAll(dir)
	socket := filepath.Join(dir, "driver.sock")

	cmd := exec.Command(d.spec.Command[0], d.spec.Command[1:]...)
	cmd.Dir = d.spec.Dir
	cmd.Env = d.environment(socket)
	cmd.Stdout = &lineLogger{log: d.log, stream: "stdout"}
	cmd.Stderr = &lineLogger{log: d.log, stream: "stderr"}
	cmd.WaitDelay = stopGrace
	configure(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return time.Time{}, err
	}
	if err := cmd.Start(); err != nil {
		return time.Time{}, fmt.Errorf("cannot start %s: %v", filepath.Base(d.spec.Command[0]), unwrapExec(err))
	}
	proc := &process{done: make(chan struct{})}
	go func() {
		proc.err = cmd.Wait()
		close(proc.done)
	}()
	defer func() {
		stdin.Close()
		d.dropConn()
		terminate(cmd, proc.done)
	}()

	conn, err := grpc.NewClient("unix:"+socket,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMessageBytes), grpc.MaxCallSendMsgSize(maxMessageBytes)),
	)
	if err != nil {
		return time.Time{}, err
	}
	defer conn.Close()

	if err := waitForSocket(ctx, socket, proc); err != nil {
		return time.Time{}, err
	}
	hello, err := d.handshake(ctx, conn, proc)
	if err != nil {
		return time.Time{}, err
	}
	return d.watchHealth(ctx, conn, proc, hello)
}

// environment builds the driver's clean environment: its listed secrets and the socket path.
func (d *Driver) environment(socket string) []string {
	env := make([]string, 0, len(d.spec.Secrets)+1)
	for name, value := range d.spec.Secrets {
		env = append(env, name+"="+value)
	}
	slices.Sort(env)
	return append(env, SocketEnv+"="+socket)
}

// waitForSocket waits until the driver has created its socket.
func waitForSocket(ctx context.Context, socket string, proc *process) error {
	deadline := time.After(startTimeout)
	for {
		if _, err := os.Stat(socket); err == nil {
			return nil
		}
		select {
		case <-proc.done:
			return exitError(proc.err)
		case <-ctx.Done():
			return ctx.Err()
		case <-deadline:
			return fmt.Errorf("did not listen on its socket within %s", startTimeout)
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// handshake retries until the driver answers, then checks its protocol version and kind.
func (d *Driver) handshake(ctx context.Context, conn *grpc.ClientConn, proc *process) (*driverv1.HandshakeResponse, error) {
	client := driverv1.NewDriverServiceClient(conn)
	deadline := time.Now().Add(startTimeout)
	for {
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		res, err := client.Handshake(callCtx, &driverv1.HandshakeRequest{ProtocolVersions: []string{ProtocolVersion}})
		cancel()
		if err == nil {
			return res, d.checkHandshake(res)
		}
		select {
		case <-proc.done:
			return nil, exitError(proc.err)
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("did not answer the handshake within %s", startTimeout)
		}
	}
}

// checkHandshake refuses a driver that speaks another protocol version or is of another kind.
func (d *Driver) checkHandshake(res *driverv1.HandshakeResponse) error {
	if res.GetProtocolVersion() != ProtocolVersion {
		return fmt.Errorf("%w: driver speaks protocol %q; this engine speaks %q", errFatal,
			label(res.GetProtocolVersion()), ProtocolVersion)
	}
	if kind := kindName(res.GetKind()); kind != d.spec.Kind {
		return fmt.Errorf("%w: driver says it is of kind %q, but nexalware.toml says %q", errFatal, kind, d.spec.Kind)
	}
	return nil
}

// watchHealth publishes the driver once ready, then checks its health until it stops.
func (d *Driver) watchHealth(ctx context.Context, conn *grpc.ClientConn, proc *process, hello *driverv1.HandshakeResponse) (time.Time, error) {
	client := driverv1.NewDriverServiceClient(conn)
	var readyAt time.Time
	missed := 0
	for {
		callCtx, cancel := context.WithTimeout(ctx, callTimeout)
		res, err := client.Health(callCtx, &driverv1.HealthRequest{})
		cancel()
		switch {
		case ctx.Err() != nil:
			return readyAt, ctx.Err()
		case err != nil:
			missed++
			if missed >= healthFailures {
				return readyAt, fmt.Errorf("missed %d health checks in a row", missed)
			}
		case res.GetReady():
			missed = 0
			if readyAt.IsZero() {
				readyAt = time.Now()
				d.publish(conn, hello)
			}
		default:
			missed = 0
			reason := "driver says it is not ready: " + label(res.GetReason())
			if !readyAt.IsZero() {
				return readyAt, errors.New(reason)
			}
			d.setState(Status{State: Starting, Reason: reason}, false)
		}
		every := healthEvery
		if readyAt.IsZero() {
			every = min(every, 200*time.Millisecond)
		}
		select {
		case <-proc.done:
			return readyAt, exitError(proc.err)
		case <-ctx.Done():
			return readyAt, ctx.Err()
		case <-time.After(every):
		}
	}
}

// publish makes the connection available and reports the driver ready.
func (d *Driver) publish(conn *grpc.ClientConn, hello *driverv1.HandshakeResponse) {
	d.mu.Lock()
	d.conn = conn
	d.mu.Unlock()
	d.setState(Status{State: Ready, Version: label(hello.GetVersion())}, true)
	d.log.Info("driver ready", "kind", d.spec.Kind, "reports_name", label(hello.GetName()),
		"version", label(hello.GetVersion()))
}

// dropConn withdraws the connection before the process is stopped.
func (d *Driver) dropConn() {
	d.mu.Lock()
	d.conn = nil
	d.mu.Unlock()
}

// setState records a new state, keeping the restart count and, unless replaced, the version.
func (d *Driver) setState(s Status, keepVersion bool) {
	d.mu.Lock()
	s.Restarts = d.status.Restarts
	if !keepVersion && s.Version == "" {
		s.Version = d.status.Version
	}
	changed := s.State != d.status.State || s.Reason != d.status.Reason
	d.status = s
	watchers := make([]chan struct{}, 0, len(d.watchers))
	for ch := range d.watchers {
		watchers = append(watchers, ch)
	}
	d.mu.Unlock()
	if !changed {
		return
	}
	for _, ch := range watchers {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// process is a started driver program; done closes once it has exited and err is set.
type process struct {
	done chan struct{}
	err  error
}

// exitError describes how the process ended.
func exitError(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("exited with %s", exit.ProcessState.String())
	}
	if err == nil {
		return errors.New("exited")
	}
	return fmt.Errorf("exited: %w", err)
}

// unwrapExec drops the command line from start errors so logs show only the cause.
func unwrapExec(err error) error {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return pathErr.Err
	}
	var execErr *exec.Error
	if errors.As(err, &execErr) {
		return execErr.Err
	}
	return err
}

// kindName converts a handshake kind to its manifest name.
func kindName(k driverv1.Kind) string {
	switch k {
	case driverv1.Kind_KIND_MODEL:
		return KindModel
	case driverv1.Kind_KIND_TOOL:
		return KindTool
	}
	return "unspecified"
}

// reasonText returns an error's message without the fatal marker.
func reasonText(err error) string {
	if err == nil {
		return ""
	}
	return strings.TrimPrefix(err.Error(), errFatal.Error()+": ")
}

// label bounds and cleans a string a driver reported, for logs and status.
func label(s string) string {
	return clean(s, maxLabel)
}

// clean drops control characters and cuts a string to at most limit bytes.
func clean(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
	if len(s) > limit {
		s = strings.ToValidUTF8(s[:limit], "")
	}
	return s
}
