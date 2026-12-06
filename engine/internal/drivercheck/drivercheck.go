// Package drivercheck checks that a driver program follows the driver protocol.
package drivercheck

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
)

// Timings for one run.
const (
	startLimit = 20 * time.Second
	checkLimit = 30 * time.Second
	exitLimit  = 5 * time.Second
)

var (
	modelNamePattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,128}$`)
	speechFormats    = []string{"wav", "mp3", "flac", "ogg"}
)

// Options configure one run.
//
// Fields:
//
//	Kind: What the driver provides, "model" or "tool"; empty means "model".
//	Command: The driver program and its arguments.
//	Dir: The directory it runs in.
//	Secrets: The variables it receives, as the engine would pass them.
//	Model: The chat model to call; empty uses the first one the driver lists.
//	Run: Only checks whose name contains this text.
//	Verbose: Show the driver's output when a check fails.
//	Out: Where results are printed.
type Options struct {
	Kind    string
	Command []string
	Dir     string
	Secrets map[string]string
	Model   string
	Run     string
	Verbose bool
	Out     io.Writer
}

// Status is a check's outcome.
type Status string

// Outcomes.
const (
	Pass Status = "PASS"
	Fail Status = "FAIL"
	Skip Status = "SKIP"
)

// Result is one check's outcome.
type Result struct {
	Name   string
	Status Status
	Detail string
	Took   time.Duration
}

// session is what the checks share.
type session struct {
	opts     Options
	driver   *driverhost.Driver
	conn     grpc.ClientConnInterface
	describe *driverv1.DescribeResponse
	model    string
	tools    []*driverv1.DriverTool
}

// check is one named check; it returns errSkip with a reason to skip.
type check struct {
	name string
	run  func(ctx context.Context, s *session) error
}

// skipError marks a check that does not apply to this driver.
type skipError struct{ reason string }

// Error returns the reason.
func (e skipError) Error() string { return e.reason }

// common are the checks every driver passes first.
var common = []check{
	{"handshake/identifies-itself", checkIdentity},
	{"handshake/refuses-another-protocol", checkOtherProtocol},
	{"health/ready", checkHealth},
}

// lifecycle is the check every driver passes last.
var lifecycle = check{"lifecycle/stays-up", checkStaysUp}

// checksFor lists every check for a kind of driver in order; later ones use what earlier ones learned.
func checksFor(kind string) []check {
	own := modelChecks
	if kind == driverhost.KindTool {
		own = toolChecks
	}
	return append(append(slices.Clone(common), own...), lifecycle)
}

// modelChecks are the checks for model drivers, after the handshake and health checks.
var modelChecks = []check{
	{"models/describe", checkDescribe},
	{"chat/complete", checkComplete},
	{"chat/stream", checkStream},
	{"chat/unknown-model", checkUnknownModel},
	{"chat/survives-a-cancelled-stream", checkCancel},
	{"voice/transcribe", checkTranscribe},
	{"voice/synthesize", checkSynthesize},
}

// Run starts the driver, runs the checks and prints the results.
func Run(ctx context.Context, opts Options) ([]Result, error) {
	if len(opts.Command) == 0 {
		return nil, errors.New("no driver command given")
	}
	if opts.Kind == "" {
		opts.Kind = driverhost.KindModel
	}
	if !slices.Contains(driverhost.Kinds, opts.Kind) {
		return nil, fmt.Errorf("-kind must be one of %s", strings.Join(driverhost.Kinds, ", "))
	}
	output := &lockedBuffer{}
	fmt.Fprintf(opts.Out, "Checking %s against driver protocol %s.\n", opts.Command[0], driverhost.ProtocolVersion)
	if opts.Kind == driverhost.KindModel {
		fmt.Fprintln(opts.Out, "Chat and voice checks make a few small calls to the driver's models.")
	} else {
		fmt.Fprintln(opts.Out, "Only a tool that changes and touches nothing is called, so no messages are sent and no money is spent.")
	}
	fmt.Fprintln(opts.Out)

	started := time.Now()
	d := driverhost.New(driverhost.Spec{
		Name: "driver-test", Kind: opts.Kind, Command: opts.Command, Dir: opts.Dir, Secrets: opts.Secrets,
	}, slog.New(slog.NewTextHandler(output, nil)))
	d.Start()
	defer func() {
		stopCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = d.Stop(stopCtx)
	}()

	var results []Result
	report := func(r Result) {
		results = append(results, r)
		fmt.Fprintf(opts.Out, "%s  %s (%.2fs)\n", r.Status, r.Name, r.Took.Seconds())
		if r.Detail != "" {
			fmt.Fprintf(opts.Out, "      %s\n", r.Detail)
		}
	}

	startErr := waitReady(ctx, d)
	report(resultOf("start/handshake", startErr, time.Since(started)))
	s := &session{opts: opts, driver: d, conn: d.Conn()}
	for _, c := range checksFor(opts.Kind) {
		if opts.Run != "" && !strings.Contains(c.name, opts.Run) && !needed(c.name) {
			continue
		}
		if startErr != nil {
			report(Result{Name: c.name, Status: Skip, Detail: "the driver did not start"})
			continue
		}
		began := time.Now()
		checkCtx, cancel := context.WithTimeout(ctx, checkLimit)
		err := c.run(checkCtx, s)
		cancel()
		if opts.Run != "" && !strings.Contains(c.name, opts.Run) {
			continue
		}
		report(resultOf(c.name, err, time.Since(began)))
	}
	if opts.Run == "" || strings.Contains("lifecycle/exits-when-input-closes", opts.Run) {
		began := time.Now()
		report(resultOf("lifecycle/exits-when-input-closes", checkExitsOnClose(ctx, opts), time.Since(began)))
	}

	counts := map[Status]int{}
	for _, r := range results {
		counts[r.Status]++
	}
	if counts[Fail] > 0 && opts.Verbose && output.Len() > 0 {
		fmt.Fprintf(opts.Out, "\ndriver output:\n%s", output.String())
	}
	fmt.Fprintf(opts.Out, "\n%d passed, %d failed, %d skipped\n", counts[Pass], counts[Fail], counts[Skip])
	if counts[Fail] > 0 {
		hint := ""
		if !opts.Verbose {
			hint = "; run with -v to see the driver's output"
		}
		return results, fmt.Errorf("%d checks failed%s", counts[Fail], hint)
	}
	return results, nil
}

// needed reports whether a check must run, even when filtered out, because later checks use its findings.
func needed(name string) bool {
	return name == "models/describe" || name == "tools/list"
}

// resultOf turns a check's error into a result.
func resultOf(name string, err error, took time.Duration) Result {
	var skip skipError
	switch {
	case err == nil:
		return Result{Name: name, Status: Pass, Took: took}
	case errors.As(err, &skip):
		return Result{Name: name, Status: Skip, Detail: skip.reason, Took: took}
	}
	return Result{Name: name, Status: Fail, Detail: err.Error(), Took: took}
}

// waitReady waits until the driver is ready, or reports why it never became ready.
func waitReady(ctx context.Context, d *driverhost.Driver) error {
	changes, stop := d.Watch()
	defer stop()
	limit := time.After(startLimit)
	for {
		st := d.Status()
		switch st.State {
		case driverhost.Ready:
			return nil
		case driverhost.Restarting, driverhost.Failed:
			return errors.New(st.Reason)
		}
		select {
		case <-changes:
		case <-limit:
			return fmt.Errorf("not ready after %s: %s", startLimit, orText(st.Reason, "no answer to the handshake"))
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// lockedBuffer collects the driver's output from several goroutines.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends to the buffer.
func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// Len returns the bytes collected.
func (b *lockedBuffer) Len() int {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Len()
}

// String returns what was collected.
func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// orText returns s unless it is empty, else fallback.
func orText(s, fallback string) string {
	if s == "" {
		return fallback
	}
	return s
}

// codeOf returns an error's gRPC code.
func codeOf(err error) codes.Code {
	return status.Code(err)
}

// speechFormatKnown reports whether a format is one the engine accepts.
func speechFormatKnown(format string) bool {
	return slices.Contains(speechFormats, format)
}
