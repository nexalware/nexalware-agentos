package conformance

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"

	agentosv1 "github.com/nexalware/agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/agentos/engine/internal/kernel"
	"github.com/nexalware/agentos/engine/internal/modules/models"
	"github.com/nexalware/agentos/engine/internal/transport"
)

const testCatalog = `
[[chat]]
model = "fake/down-top"
tier = "frontier"
context_window = 100_000

[[chat]]
model = "fake/down-std"
tier = "standard"
context_window = 100_000

[[chat]]
model = "backup/echo-std"
tier = "standard"
context_window = 100_000

[[chat]]
model = "fake/echo"
tier = "small"
context_window = 100_000

[[chat]]
model = "backup/echo"
tier = "small"
context_window = 100_000

[[transcription]]
model = "fake/whisper"

[[speech]]
model = "fake/voice"
voices = ["alto", "bass"]
formats = ["wav"]
`

// engineSpec is how a scenario wants its engine.
//
// Fields:
//
//	Mode: "normal" (the default), "unreachable" or "old_engine".
//	Token: The token the engine requires; empty requires none.
//	RunnerToken: The token the runner receives.
type engineSpec struct {
	Mode        string `json:"mode"`
	Token       string `json:"token"`
	RunnerToken string `json:"runner_token"`
}

// testEngine is a running engine for one scenario.
type testEngine struct {
	address string
	logs    *syncBuffer
	stop    func() error
}

// startEngine starts the engine a scenario asks for, wired to the fake providers.
func startEngine(spec engineSpec, fake *fakeProviders, dir string) (*testEngine, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	address := "tcp:" + listener.Addr().String()
	switch spec.Mode {
	case "unreachable":
		listener.Close()
		return &testEngine{address: address, logs: &syncBuffer{}, stop: func() error { return nil }}, nil
	case "old_engine":
		server := grpc.NewServer()
		agentosv1.RegisterEngineServer(server, oldEngine{})
		go server.Serve(listener)
		return &testEngine{address: address, logs: &syncBuffer{}, stop: func() error { server.Stop(); return nil }}, nil
	case "", "normal":
	default:
		listener.Close()
		return nil, fmt.Errorf("unknown engine mode %q", spec.Mode)
	}

	catalog := filepath.Join(dir, "catalog.toml")
	config := filepath.Join(dir, "nexalware.toml")
	settings := fmt.Sprintf(`[models]
catalog = %q
circuit_failure_threshold = 1000
timeout_seconds = 20
attempt_timeout_seconds = 10

[models.providers.fake]
kind = "openai_compatible"
base_url = %q

[models.providers.backup]
kind = "openai_compatible"
base_url = %q
`, catalog, fake.baseURL("fake"), fake.baseURL("backup"))
	if err := os.WriteFile(catalog, []byte(testCatalog), 0o600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(config, []byte(settings), 0o600); err != nil {
		return nil, err
	}
	base := map[string]string{}
	if spec.Token != "" {
		base["NEXALWARE_ENGINE_TOKEN"] = spec.Token
	}
	logs := &syncBuffer{}
	engine := kernel.New(kernel.Options{
		Files:   kernel.Files{Config: config, Env: filepath.Join(dir, "missing.env"), Base: base},
		Version: "conformance",
		Modules: []kernel.Module{models.NewModule()},
		Log:     slog.New(slog.NewJSONHandler(logs, nil)),
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- engine.RunOn(ctx, listener) }()
	stop := func() error {
		cancel()
		return <-done
	}
	return &testEngine{address: address, logs: logs, stop: stop}, nil
}

// usage returns the engine's usage records so far.
func (e *testEngine) usage() []any {
	var records []any
	scanner := bufio.NewScanner(bytes.NewReader(e.logs.Bytes()))
	for scanner.Scan() {
		var record map[string]any
		if json.Unmarshal(scanner.Bytes(), &record) == nil && record["msg"] == "usage" {
			records = append(records, record)
		}
	}
	return records
}

// oldEngine is an engine that speaks a protocol no current SDK supports.
type oldEngine struct {
	agentosv1.UnimplementedEngineServer
}

// Hello refuses every protocol version, as an engine from another major version would.
func (oldEngine) Hello(context.Context, *agentosv1.HelloRequest) (*agentosv1.HelloResponse, error) {
	return nil, transport.Error(codes.FailedPrecondition, "protocol_mismatch",
		"this engine speaks protocol v0; upgrade the SDK or the engine")
}

// syncBuffer is a log destination safe for concurrent writes and reads.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends log output.
func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// Bytes returns a copy of everything written.
func (b *syncBuffer) Bytes() []byte {
	b.mu.Lock()
	defer b.mu.Unlock()
	return bytes.Clone(b.buf.Bytes())
}

// tail returns the last lines written, for failure reports.
func (b *syncBuffer) tail(lines int) string {
	all := strings.Split(strings.TrimSpace(string(b.Bytes())), "\n")
	return strings.Join(all[max(0, len(all)-lines):], "\n")
}
