package mcp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	maxRedirects = 5
	closeWait    = 3 * time.Second
)

// Remote is how to reach a server on the internet.
//
// Fields:
//
//	URL: Its address: https, or http on this computer.
//	Headers: Headers sent with every request, secrets already filled in.
//	Token: Returns the signed-in account's access token; nil when the server needs no sign-in.
//	HTTP: The HTTP client; nil uses one with sensible limits.
type Remote struct {
	URL     string
	Headers map[string]string
	Token   func(ctx context.Context) (string, error)
	HTTP    *http.Client
}

// NeedsSignIn is returned when a server on the internet answers that it needs a sign-in.
//
// Fields:
//
//	URL: The server's address.
//	Challenge: The server's WWW-Authenticate header, which says where to sign in.
type NeedsSignIn struct {
	URL       string
	Challenge string
}

// Error says that a sign-in is needed.
func (e *NeedsSignIn) Error() string {
	return "the server needs you to sign in"
}

// CheckURL checks that an address is https, or http on this computer.
func CheckURL(address string) (*url.URL, error) {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("%q is not a web address; write it in full, e.g. https://mcp.example.com/mcp", address)
	}
	switch u.Scheme {
	case "https":
		return u, nil
	case "http":
		if loopback(u.Hostname()) {
			return u, nil
		}
		return nil, fmt.Errorf("%s uses http, which anyone on the way can read; use https (http is only for servers on this computer)", address)
	}
	return nil, fmt.Errorf("%q must start with https://", address)
}

// loopback reports whether a host is this computer.
func loopback(host string) bool {
	if host == "localhost" {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// defaultHTTP is the HTTP client for servers: it never follows a redirect to plain http elsewhere.
func defaultHTTP() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			TLSHandshakeTimeout:   15 * time.Second,
			ResponseHeaderTimeout: 2 * time.Minute,
			IdleConnTimeout:       90 * time.Second,
			MaxIdleConnsPerHost:   4,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return errors.New("too many redirects")
			}
			if _, err := CheckURL(req.URL.String()); err != nil {
				return fmt.Errorf("refused a redirect: %w", err)
			}
			return nil
		},
	}
}

// remote talks to a server on the internet with Streamable HTTP.
type remote struct {
	r       Remote
	c       *Client
	mu      sync.Mutex
	session string
	version string
}

// Connect opens an MCP session with a server on the internet.
func Connect(ctx context.Context, r Remote, clientVersion string, log *slog.Logger) (*Client, error) {
	if _, err := CheckURL(r.URL); err != nil {
		return nil, err
	}
	if r.HTTP == nil {
		r.HTTP = defaultHTTP()
	}
	c := newClient(log)
	c.t = &remote{r: r, c: c}
	if err := c.initialize(ctx, clientVersion); err != nil {
		c.end(err)
		return nil, err
	}
	return c, nil
}

// headers adds the headers every request carries.
func (t *remote) headers(ctx context.Context, req *http.Request) error {
	for name, value := range t.r.Headers {
		req.Header.Set(name, value)
	}
	if t.r.Token != nil {
		token, err := t.r.Token(ctx)
		if err != nil {
			return err
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.session != "" {
		req.Header.Set("Mcp-Session-Id", t.session)
	}
	if t.version != "" {
		req.Header.Set("MCP-Protocol-Version", t.version)
	}
	return nil
}

// send posts one message; answers come back in the reply, as JSON or as an event stream.
func (t *remote) send(ctx context.Context, message []byte) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, t.r.URL, bytes.NewReader(message))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	if err := t.headers(ctx, req); err != nil {
		return err
	}
	resp, err := t.r.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("the server could not be reached: %w", err)
	}
	if id := resp.Header.Get("Mcp-Session-Id"); id != "" {
		t.mu.Lock()
		if t.session == "" {
			t.session = id
		}
		t.mu.Unlock()
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized:
		resp.Body.Close()
		return &NeedsSignIn{URL: t.r.URL, Challenge: resp.Header.Get("WWW-Authenticate")}
	case resp.StatusCode == http.StatusNotFound && t.hasSession():
		resp.Body.Close()
		err := errors.New("the server ended the session")
		t.c.end(err)
		return err
	case resp.StatusCode == http.StatusAccepted || resp.StatusCode == http.StatusNoContent:
		resp.Body.Close()
		return nil
	case resp.StatusCode/100 != 2:
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 2048))
		resp.Body.Close()
		return fmt.Errorf("the server answered %s: %s", resp.Status, clipText(strings.TrimSpace(string(body)), 300))
	}
	kind, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if kind == "text/event-stream" {
		go t.stream(resp.Body)
		return nil
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxMessage+1))
	if err != nil {
		return fmt.Errorf("the server's answer could not be read: %w", err)
	}
	if len(body) > maxMessage {
		return fmt.Errorf("the server sent an answer larger than %d MB", maxMessage>>20)
	}
	if trimmed := bytes.TrimSpace(body); len(trimmed) > 0 {
		t.c.deliver(trimmed)
	}
	return nil
}

// hasSession reports whether the server gave a session id.
func (t *remote) hasSession() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.session != ""
}

// stream passes each message of an event stream to the client, until the server ends it.
func (t *remote) stream(body io.ReadCloser) {
	defer body.Close()
	reader := bufio.NewReaderSize(body, 64<<10)
	var data bytes.Buffer
	event := ""
	for {
		line, err := reader.ReadString('\n')
		line = strings.TrimRight(line, "\r\n")
		switch {
		case line == "":
			if data.Len() > 0 && (event == "" || event == "message") {
				t.c.deliver(append([]byte(nil), bytes.TrimSpace(data.Bytes())...))
			}
			data.Reset()
			event = ""
		case strings.HasPrefix(line, "data:"):
			if data.Len()+len(line) > maxMessage {
				t.c.log.Warn("an MCP server sent an event larger than the limit; it was dropped")
				return
			}
			if data.Len() > 0 {
				data.WriteByte('\n')
			}
			data.WriteString(strings.TrimPrefix(strings.TrimPrefix(line, "data:"), " "))
		case strings.HasPrefix(line, "event:"):
			event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		}
		if err != nil {
			if data.Len() > 0 && (event == "" || event == "message") {
				t.c.deliver(append([]byte(nil), bytes.TrimSpace(data.Bytes())...))
			}
			return
		}
	}
}

// setVersion sends the agreed protocol version with every later request.
func (t *remote) setVersion(version string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.version = version
}

// close ends the session on the server, when it gave one.
func (t *remote) close() error {
	t.mu.Lock()
	session := t.session
	t.mu.Unlock()
	if session == "" {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), closeWait)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, t.r.URL, nil)
	if err != nil {
		return err
	}
	if err := t.headers(ctx, req); err != nil {
		return nil
	}
	resp, err := t.r.HTTP.Do(req)
	if err == nil {
		resp.Body.Close()
	}
	return nil
}
