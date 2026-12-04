package mcp

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

var quiet = slog.New(slog.DiscardHandler)

func TestMain(m *testing.M) {
	if os.Getenv("FAKE_MCP_PROGRAM") == "1" {
		fakeProgram()
		return
	}
	os.Exit(m.Run())
}

// fakeServer answers like a small MCP server with three tools; cancelled records cancelled calls.
type fakeServer struct {
	mu        sync.Mutex
	cancelled []string
	release   chan struct{}
}

// handle answers one message, or returns nil for notifications.
func (f *fakeServer) handle(raw []byte) []byte {
	var m envelope
	if json.Unmarshal(raw, &m) != nil || len(m.ID) == 0 {
		if m.Method == "notifications/cancelled" {
			var p struct {
				RequestID json.RawMessage `json:"requestId"`
			}
			_ = json.Unmarshal(m.Params, &p)
			f.mu.Lock()
			f.cancelled = append(f.cancelled, string(p.RequestID))
			f.mu.Unlock()
			if f.release != nil {
				close(f.release)
			}
		}
		return nil
	}
	result := map[string]any{}
	switch m.Method {
	case "initialize":
		result = map[string]any{"protocolVersion": "2025-06-18", "capabilities": map[string]any{"tools": map[string]any{}},
			"serverInfo": map[string]string{"name": "fake", "version": "1.0"}}
	case "tools/list":
		var p struct {
			Cursor string `json:"cursor"`
		}
		_ = json.Unmarshal(m.Params, &p)
		if p.Cursor == "" {
			result = map[string]any{"tools": []map[string]any{{"name": "echo", "inputSchema": map[string]any{"type": "object"}}}, "nextCursor": "2"}
		} else {
			result = map[string]any{"tools": []map[string]any{{"name": "fail", "inputSchema": map[string]any{"type": "object"}},
				{"name": "slow", "inputSchema": map[string]any{"type": "object"}}}}
		}
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		_ = json.Unmarshal(m.Params, &p)
		switch p.Name {
		case "echo":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "you said " + string(p.Arguments)}}}
		case "fail":
			result = map[string]any{"content": []map[string]any{{"type": "text", "text": "no such issue"}}, "isError": true}
		case "slow":
			if f.release != nil {
				<-f.release
			}
			return nil
		default:
			return reply(m.ID, nil, &RPCError{Code: -32602, Message: "unknown tool " + p.Name})
		}
	}
	return reply(m.ID, result, nil)
}

// reply makes a JSON-RPC answer.
func reply(id json.RawMessage, result any, rpcErr *RPCError) []byte {
	m := map[string]any{"jsonrpc": "2.0", "id": id}
	if rpcErr != nil {
		m["error"] = rpcErr
	} else {
		m["result"] = result
	}
	raw, _ := json.Marshal(m)
	return raw
}

// fakeProgram is the fake server as a program: it also pings the client, says its tools changed,
// writes to its error output, prints its environment on "env" and crashes on "crash".
func fakeProgram() {
	f := &fakeServer{release: make(chan struct{})}
	out := bufio.NewWriter(os.Stdout)
	var mu sync.Mutex
	write := func(raw []byte) {
		mu.Lock()
		defer mu.Unlock()
		out.Write(append(raw, '\n'))
		out.Flush()
	}
	fmt.Fprintln(os.Stderr, "fake server starting")
	write([]byte(`{"jsonrpc":"2.0","id":"p1","method":"ping"}`))
	write([]byte(`{"jsonrpc":"2.0","method":"notifications/tools/list_changed"}`))
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1<<20), 1<<20)
	for scanner.Scan() {
		line := append([]byte(nil), scanner.Bytes()...)
		var m envelope
		_ = json.Unmarshal(line, &m)
		if m.Method == "tools/call" {
			var p struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(m.Params, &p)
			switch p.Name {
			case "crash":
				fmt.Fprintln(os.Stderr, "boom: the fake server crashed")
				os.Exit(3)
			case "env":
				write(reply(m.ID, map[string]any{"content": []map[string]any{{"type": "text",
					"text": os.Getenv("FAKE_SECRET") + "|" + os.Getenv("ENGINE_ONLY") + "|" + os.Getenv("PATH")}}}, nil))
				continue
			}
		}
		go func() {
			if answer := f.handle(line); answer != nil {
				write(answer)
			}
		}()
	}
}

// startProgram starts the test binary as a fake MCP program.
func startProgram(t *testing.T, env map[string]string) *Client {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if env == nil {
		env = map[string]string{}
	}
	env["FAKE_MCP_PROGRAM"] = "1"
	c, err := Start(t.Context(), Program{Command: []string{exe}, Folder: t.TempDir(), Env: env}, "test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { c.Close() })
	return c
}

func TestAProgramListsItsToolsOverPagesAndAnswersCalls(t *testing.T) {
	c := startProgram(t, nil)
	if info := c.Info(); info.Name != "fake" || info.Protocol != "2025-06-18" {
		t.Fatalf("info = %+v", info)
	}
	tools, err := c.ListTools(t.Context())
	if err != nil || len(tools) != 3 || tools[0].Name != "echo" || tools[2].Name != "slow" {
		t.Fatalf("tools = %+v, err = %v", tools, err)
	}
	got, err := c.CallTool(t.Context(), "echo", json.RawMessage(`{"x":1}`))
	if err != nil || got.IsError || got.Content[0].Text != `you said {"x":1}` {
		t.Fatalf("echo = %+v, err = %v", got, err)
	}
	failed, err := c.CallTool(t.Context(), "fail", nil)
	if err != nil || !failed.IsError {
		t.Fatalf("fail = %+v, err = %v", failed, err)
	}
	var rpc *RPCError
	if _, err := c.CallTool(t.Context(), "nope", nil); !errors.As(err, &rpc) || rpc.Code != -32602 {
		t.Fatalf("unknown tool err = %v", err)
	}
	if !strings.Contains(c.Stderr(), "fake server starting") {
		t.Errorf("stderr = %q", c.Stderr())
	}
}

func TestAProgramGetsOnlyItsOwnSecretsAndWhatProgramsNeed(t *testing.T) {
	t.Setenv("ENGINE_ONLY", "engine-secret")
	c := startProgram(t, map[string]string{"FAKE_SECRET": "mine"})
	got, err := c.CallTool(t.Context(), "env", nil)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.SplitN(got.Content[0].Text, "|", 3)
	if parts[0] != "mine" || parts[1] != "" || parts[2] == "" {
		t.Fatalf("the program saw %q", got.Content[0].Text)
	}
}

func TestACancelledCallTellsTheProgram(t *testing.T) {
	c := startProgram(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := c.CallTool(ctx, "slow", nil); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("err = %v", err)
	}
	got, err := c.CallTool(t.Context(), "echo", nil)
	if err != nil || len(got.Content) == 0 {
		t.Fatalf("the program stopped answering after a cancel: %v", err)
	}
}

func TestAProgramThatCrashesSaysWhy(t *testing.T) {
	c := startProgram(t, nil)
	_, err := c.CallTool(t.Context(), "crash", nil)
	if err == nil {
		t.Fatal("no error")
	}
	select {
	case <-c.Done():
	case <-time.After(5 * time.Second):
		t.Fatal("the client did not notice the program ended")
	}
	if !strings.Contains(c.Err().Error(), "boom: the fake server crashed") {
		t.Fatalf("err = %v", c.Err())
	}
	if _, err := c.CallTool(t.Context(), "echo", nil); err == nil || !strings.Contains(err.Error(), "not connected") {
		t.Fatalf("a call after the crash: %v", err)
	}
}

func TestAMissingProgramFailsToStart(t *testing.T) {
	_, err := Start(t.Context(), Program{Command: []string{"no-such-mcp-program-xyz"}, Folder: t.TempDir()}, "test", quiet)
	if err == nil {
		t.Fatal("started a program that does not exist")
	}
}

// fakeHTTP serves the fake server over Streamable HTTP: tools/list answers as an event stream,
// everything else as JSON; with token set, requests without it get 401.
func fakeHTTP(t *testing.T, token string) (*httptest.Server, *fakeServer, *[]string) {
	t.Helper()
	f := &fakeServer{}
	var seen []string
	var mu sync.Mutex
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		seen = append(seen, r.Method+" session="+r.Header.Get("Mcp-Session-Id")+" version="+r.Header.Get("MCP-Protocol-Version")+
			" key="+r.Header.Get("X-Key"))
		mu.Unlock()
		if token != "" && r.Header.Get("Authorization") != "Bearer "+token {
			w.Header().Set("WWW-Authenticate", `Bearer resource_metadata="https://example.com/.well-known/oauth-protected-resource"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if r.Method == http.MethodDelete {
			w.WriteHeader(http.StatusOK)
			return
		}
		raw, _ := io.ReadAll(r.Body)
		answer := f.handle(raw)
		if answer == nil {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		var m envelope
		_ = json.Unmarshal(raw, &m)
		if m.Method == "initialize" {
			w.Header().Set("Mcp-Session-Id", "s-123")
		}
		if m.Method == "tools/list" {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{}}\n\n")
			fmt.Fprintf(w, "data: %s\n\n", answer)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(answer)
	}))
	t.Cleanup(server.Close)
	return server, f, &seen
}

func TestAServerOnTheInternetKeepsItsSessionAndStreams(t *testing.T) {
	server, _, seen := fakeHTTP(t, "")
	c, err := Connect(t.Context(), Remote{URL: server.URL, Headers: map[string]string{"X-Key": "k1"}}, "test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	tools, err := c.ListTools(t.Context())
	if err != nil || len(tools) != 3 {
		t.Fatalf("tools = %v, err = %v", tools, err)
	}
	got, err := c.CallTool(t.Context(), "echo", json.RawMessage(`{"a":"b"}`))
	if err != nil || got.Content[0].Text != `you said {"a":"b"}` {
		t.Fatalf("echo = %+v, err = %v", got, err)
	}
	c.Close()
	first, last := (*seen)[0], (*seen)[len(*seen)-1]
	if first != "POST session= version= key=k1" || last != "DELETE session=s-123 version=2025-06-18 key=k1" {
		t.Fatalf("requests = %v", *seen)
	}
}

func TestAServerThatNeedsASignInSaysSo(t *testing.T) {
	server, _, _ := fakeHTTP(t, "secret-token")
	_, err := Connect(t.Context(), Remote{URL: server.URL}, "test", quiet)
	var signIn *NeedsSignIn
	if !errors.As(err, &signIn) || !strings.Contains(signIn.Challenge, "resource_metadata") {
		t.Fatalf("err = %v", err)
	}
	token := func(context.Context) (string, error) { return "secret-token", nil }
	c, err := Connect(t.Context(), Remote{URL: server.URL, Token: token}, "test", quiet)
	if err != nil {
		t.Fatal(err)
	}
	c.Close()
}

func TestOnlySafeAddressesAreUsed(t *testing.T) {
	for address, ok := range map[string]bool{
		"https://mcp.example.com/mcp": true,
		"http://127.0.0.1:8080/mcp":   true,
		"http://localhost/mcp":        true,
		"http://mcp.example.com/mcp":  false,
		"ftp://mcp.example.com":       false,
		"mcp.example.com":             false,
	} {
		if _, err := CheckURL(address); (err == nil) != ok {
			t.Errorf("%s: err = %v", address, err)
		}
	}
}
