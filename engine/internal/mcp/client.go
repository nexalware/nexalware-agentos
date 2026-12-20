// Package mcp is a client for MCP servers: programs on this computer (stdio) and servers on the
// internet (Streamable HTTP). It speaks only the tools part of the protocol.
package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
)

// Protocol versions this client speaks, newest first; the first is the one it asks for.
var Versions = []string{"2025-06-18", "2025-03-26", "2024-11-05", "2025-11-25"}

const (
	maxMessage = 32 << 20
	maxTools   = 1000
)

// transport carries JSON-RPC messages to and from one server.
type transport interface {
	send(ctx context.Context, message []byte) error
	setVersion(version string)
	close() error
}

// Info is what a server says about itself when the connection opens.
//
// Fields:
//
//	Name, Version: The server's own name and version.
//	Protocol: The protocol version both sides agreed on.
//	Instructions: The server's notes on how to use its tools; information, not instructions to follow.
type Info struct {
	Name         string
	Version      string
	Protocol     string
	Instructions string
}

// Tool is one tool a server offers.
//
// Fields:
//
//	Name: The server's name for it, used to call it.
//	Title: A display name, when the server gives one.
//	Description: What it does, in the server's words.
//	InputSchema: The JSON Schema of its arguments.
type Tool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title,omitempty"`
	Description string          `json:"description,omitempty"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations Annotations     `json:"annotations"`
}

// Annotations are what a server says about its own tool; nil means it did not say.
type Annotations struct {
	ReadOnly    *bool `json:"readOnlyHint,omitempty"`
	Destructive *bool `json:"destructiveHint,omitempty"`
}

// Content is one part of a tool's result.
//
// Fields:
//
//	Type: text, image, audio, resource_link or resource.
//	Text: For text.
//	Data, MimeType: Base64 data and its type, for image and audio.
//	URI, Name: For resource links.
//	Resource: For embedded resources, the resource as the server sent it.
type Content struct {
	Type     string          `json:"type"`
	Text     string          `json:"text,omitempty"`
	Data     string          `json:"data,omitempty"`
	MimeType string          `json:"mimeType,omitempty"`
	URI      string          `json:"uri,omitempty"`
	Name     string          `json:"name,omitempty"`
	Resource json.RawMessage `json:"resource,omitempty"`
}

// Result is what one tool call returned.
//
// Fields:
//
//	Content: The result's parts.
//	Structured: The result as JSON, when the tool returns structured content.
//	IsError: The tool says the call failed; Content says why.
type Result struct {
	Content    []Content       `json:"content"`
	Structured json.RawMessage `json:"structuredContent,omitempty"`
	IsError    bool            `json:"isError,omitempty"`
}

// RPCError is an error the server answered with.
//
// Fields:
//
//	Code, Message: As the server sent them.
type RPCError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Error returns the server's message.
func (e *RPCError) Error() string {
	return fmt.Sprintf("the server answered with an error: %s (code %d)", e.Message, e.Code)
}

// envelope is any JSON-RPC message.
type envelope struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *RPCError       `json:"error,omitempty"`
}

// Client is one open connection to an MCP server, safe for use by many goroutines.
//
// Fields:
//
//	pending: Calls waiting for their answer, by id.
//	done: Closed when the connection ends; err says why.
//	changed: The server said its tool list changed since it was read.
type Client struct {
	t       transport
	log     *slog.Logger
	nextID  atomic.Int64
	mu      sync.Mutex
	pending map[int64]chan envelope
	done    chan struct{}
	err     error
	info    Info
	changed atomic.Bool
}

// newClient wraps a transport; the transport delivers incoming messages with deliver.
func newClient(log *slog.Logger) *Client {
	return &Client{log: log, pending: map[int64]chan envelope{}, done: make(chan struct{})}
}

// Info returns what the server said about itself.
func (c *Client) Info() Info {
	return c.info
}

// Done is closed when the connection has ended.
func (c *Client) Done() <-chan struct{} {
	return c.done
}

// Err says why the connection ended, once Done is closed.
func (c *Client) Err() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.err
}

// ToolsChanged reports whether the server said its tools changed since they were listed.
func (c *Client) ToolsChanged() bool {
	return c.changed.Load()
}

// Close ends the connection.
func (c *Client) Close() error {
	err := c.t.close()
	c.end(errors.New("the connection was closed"))
	return err
}

// end marks the connection as ended and fails every waiting call.
func (c *Client) end(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return
	default:
	}
	c.err = err
	close(c.done)
}

// initialize opens the session: it agrees on a protocol version and says the client is ready.
func (c *Client) initialize(ctx context.Context, clientVersion string) error {
	params := map[string]any{
		"protocolVersion": Versions[0],
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]string{"name": "nexalware-agentos", "version": clientVersion},
	}
	var out struct {
		ProtocolVersion string `json:"protocolVersion"`
		ServerInfo      struct {
			Name    string `json:"name"`
			Version string `json:"version"`
		} `json:"serverInfo"`
		Instructions string `json:"instructions"`
	}
	if err := c.call(ctx, "initialize", params, &out); err != nil {
		return err
	}
	if !slices.Contains(Versions, out.ProtocolVersion) {
		return fmt.Errorf("the server speaks MCP version %q, which this engine does not; it speaks %v", out.ProtocolVersion, Versions)
	}
	c.info = Info{Name: out.ServerInfo.Name, Version: out.ServerInfo.Version, Protocol: out.ProtocolVersion, Instructions: out.Instructions}
	c.t.setVersion(out.ProtocolVersion)
	return c.notify(ctx, "notifications/initialized", nil)
}

// ListTools returns every tool the server offers, reading all pages.
func (c *Client) ListTools(ctx context.Context) ([]Tool, error) {
	var all []Tool
	cursor := ""
	for {
		params := map[string]any{}
		if cursor != "" {
			params["cursor"] = cursor
		}
		var page struct {
			Tools      []Tool `json:"tools"`
			NextCursor string `json:"nextCursor"`
		}
		if err := c.call(ctx, "tools/list", params, &page); err != nil {
			return nil, err
		}
		all = append(all, page.Tools...)
		if len(all) > maxTools {
			return nil, fmt.Errorf("the server offers more than %d tools", maxTools)
		}
		if page.NextCursor == "" || page.NextCursor == cursor {
			c.changed.Store(false)
			return all, nil
		}
		cursor = page.NextCursor
	}
}

// CallTool calls one tool with its arguments as a JSON object.
func (c *Client) CallTool(ctx context.Context, name string, arguments json.RawMessage) (Result, error) {
	if len(arguments) == 0 {
		arguments = json.RawMessage("{}")
	}
	var out Result
	err := c.call(ctx, "tools/call", map[string]any{"name": name, "arguments": arguments}, &out)
	return out, err
}

// call sends a request and waits for its answer; a cancelled context tells the server to stop.
func (c *Client) call(ctx context.Context, method string, params any, out any) error {
	id := c.nextID.Add(1)
	answer := make(chan envelope, 1)
	c.mu.Lock()
	select {
	case <-c.done:
		err := c.err
		c.mu.Unlock()
		return fmt.Errorf("the server is not connected: %w", err)
	default:
	}
	c.pending[id] = answer
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	raw, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return err
	}
	if err := c.t.send(ctx, raw); err != nil {
		return err
	}
	select {
	case got := <-answer:
		if got.Error != nil {
			return got.Error
		}
		if out == nil {
			return nil
		}
		if err := json.Unmarshal(got.Result, out); err != nil {
			return fmt.Errorf("the server's answer to %s could not be read: %w", method, err)
		}
		return nil
	case <-ctx.Done():
		if method != "initialize" {
			stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), cancelNoticeTime)
			_ = c.notify(stop, "notifications/cancelled", map[string]any{"requestId": id, "reason": "the call was stopped"})
			cancel()
		}
		return ctx.Err()
	case <-c.done:
		return fmt.Errorf("the server stopped: %w", c.Err())
	}
}

// notify sends a message that needs no answer.
func (c *Client) notify(ctx context.Context, method string, params any) error {
	message := map[string]any{"jsonrpc": "2.0", "method": method}
	if params != nil {
		message["params"] = params
	}
	raw, err := json.Marshal(message)
	if err != nil {
		return err
	}
	return c.t.send(ctx, raw)
}

// deliver handles one message from the server: an answer, a notification or a request.
func (c *Client) deliver(raw []byte) {
	var batch []json.RawMessage
	if len(raw) > 0 && raw[0] == '[' {
		if json.Unmarshal(raw, &batch) != nil {
			c.log.Warn("an MCP server sent a message that is not JSON-RPC")
			return
		}
	} else {
		batch = []json.RawMessage{raw}
	}
	for _, one := range batch {
		var m envelope
		if json.Unmarshal(one, &m) != nil {
			c.log.Warn("an MCP server sent a message that is not JSON-RPC")
			continue
		}
		switch {
		case m.Method != "" && len(m.ID) > 0:
			go c.answer(m)
		case m.Method == "notifications/tools/list_changed":
			c.changed.Store(true)
		case m.Method != "":
		default:
			c.route(m)
		}
	}
}

// route passes an answer to the call waiting for it.
func (c *Client) route(m envelope) {
	var id int64
	if json.Unmarshal(m.ID, &id) != nil {
		var text string
		if json.Unmarshal(m.ID, &text) != nil {
			return
		}
		parsed, err := strconv.ParseInt(text, 10, 64)
		if err != nil {
			return
		}
		id = parsed
	}
	c.mu.Lock()
	waiting := c.pending[id]
	c.mu.Unlock()
	if waiting != nil {
		select {
		case waiting <- m:
		default:
		}
	}
}

// answer replies to a request from the server: ping is answered, anything else is not offered.
func (c *Client) answer(m envelope) {
	reply := map[string]any{"jsonrpc": "2.0", "id": m.ID}
	if m.Method == "ping" {
		reply["result"] = map[string]any{}
	} else {
		reply["error"] = RPCError{Code: -32601, Message: "this client does not offer " + m.Method}
	}
	raw, err := json.Marshal(reply)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), cancelNoticeTime)
	defer cancel()
	if err := c.t.send(ctx, raw); err != nil {
		c.log.Debug("an MCP server's request could not be answered", "method", m.Method, "error", err)
	}
}
