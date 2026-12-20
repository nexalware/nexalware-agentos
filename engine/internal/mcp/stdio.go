package mcp

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/tidy"
)

const (
	stderrKept       = 64 << 10
	stopWait         = 2 * time.Second
	cancelNoticeTime = 2 * time.Second
)

// Program is how to start a server on this computer.
//
// Fields:
//
//	Command: The program and its arguments; the program is found on PATH.
//	Folder: Where it runs.
//	Env: Its secrets and other variables, added to the variables every program needs.
type Program struct {
	Command []string
	Folder  string
	Env     map[string]string
}

// needed are the variables of the engine's environment every program gets, so it can run: find
// programs, a home folder, a language and a temporary folder. Nothing else, such as keys, is passed.
var needed = []string{"PATH", "HOME", "USER", "LOGNAME", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "TMPDIR", "TERM", "SHELL",
	"XDG_RUNTIME_DIR", "XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME",
	"SystemRoot", "SystemDrive", "windir", "ComSpec", "PATHEXT", "TEMP", "TMP", "USERPROFILE", "USERNAME", "HOMEDRIVE",
	"HOMEPATH", "APPDATA", "LOCALAPPDATA", "ProgramData", "ProgramFiles", "ProgramFiles(x86)", "ProgramW6432",
	"CommonProgramFiles", "NUMBER_OF_PROCESSORS", "PROCESSOR_ARCHITECTURE", "OS"}

// cleanEnv is the environment a program gets: the variables in needed from the engine's own, then its own.
func cleanEnv(own map[string]string) []string {
	var env []string
	for _, name := range needed {
		if value, ok := os.LookupEnv(name); ok {
			if _, mine := own[name]; !mine {
				env = append(env, name+"="+value)
			}
		}
	}
	for name, value := range own {
		env = append(env, name+"="+value)
	}
	return env
}

// tail keeps the last stderrKept bytes a program wrote to its error output.
type tail struct {
	mu   sync.Mutex
	data []byte
}

// Write keeps p, dropping the oldest bytes past the limit.
func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.data = append(t.data, p...)
	if over := len(t.data) - stderrKept; over > 0 {
		t.data = append([]byte(nil), t.data[over:]...)
	}
	return len(p), nil
}

// String returns what was kept.
func (t *tail) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return string(t.data)
}

// stdio talks to a program over its standard input and output, one JSON message per line.
type stdio struct {
	cmd    *exec.Cmd
	in     io.WriteCloser
	mu     sync.Mutex
	stderr *tail
	exited chan struct{}
}

// Start starts a program and opens an MCP session with it.
func Start(ctx context.Context, p Program, clientVersion string, log *slog.Logger) (*Client, error) {
	if len(p.Command) == 0 {
		return nil, errors.New("the start command is empty")
	}
	cmd := exec.Command(p.Command[0], p.Command[1:]...)
	cmd.Dir = p.Folder
	cmd.Env = cleanEnv(p.Env)
	ownGroup(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	t := &stdio{cmd: cmd, in: in, stderr: &tail{}, exited: make(chan struct{})}
	cmd.Stderr = t.stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	c := newClient(log)
	c.t = t
	go func() {
		err := cmd.Wait()
		close(t.exited)
		reason := "the program ended"
		if err != nil {
			reason = "the program ended: " + err.Error()
		}
		if last := lastLine(t.stderr.String()); last != "" {
			reason += " (" + last + ")"
		}
		c.end(errors.New(reason))
	}()
	go t.read(out, c)
	if err := c.initialize(ctx, clientVersion); err != nil {
		_ = c.Close()
		return nil, &StartError{Err: err, Stderr: t.stderr.String()}
	}
	return c, nil
}

// StartError is a program that started but did not open an MCP session.
//
// Fields:
//
//	Err: Why the session did not open.
//	Stderr: The last of what the program wrote to its error output.
type StartError struct {
	Err    error
	Stderr string
}

// Error says why, with the program's last words.
func (e *StartError) Error() string {
	if last := lastLine(e.Stderr); last != "" {
		return e.Err.Error() + " (the program said: " + last + ")"
	}
	return e.Err.Error()
}

// Unwrap returns why the session did not open.
func (e *StartError) Unwrap() error {
	return e.Err
}

// Stderr returns the last of what a program wrote to its error output, or "" for other servers.
func (c *Client) Stderr() string {
	if s, ok := c.t.(*stdio); ok {
		return s.stderr.String()
	}
	return ""
}

// read passes each line the program writes to the client, until it closes its output.
func (t *stdio) read(out io.Reader, c *Client) {
	reader := bufio.NewReaderSize(out, 64<<10)
	var line []byte
	for {
		chunk, err := reader.ReadSlice('\n')
		line = append(line, chunk...)
		if errors.Is(err, bufio.ErrBufferFull) {
			if len(line) > maxMessage {
				c.end(fmt.Errorf("the program sent a message larger than %d MB", maxMessage>>20))
				_ = t.close()
				return
			}
			continue
		}
		if trimmed := bytes.TrimSpace(line); len(trimmed) > 0 {
			if trimmed[0] == '{' || trimmed[0] == '[' {
				c.deliver(append([]byte(nil), trimmed...))
			} else {
				c.log.Debug("an MCP program wrote a line that is not a message", "line", clipText(string(trimmed), 200))
			}
		}
		line = line[:0]
		if err != nil {
			return
		}
	}
}

// send writes one message as one line.
func (t *stdio) send(_ context.Context, message []byte) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	if _, err := t.in.Write(append(message, '\n')); err != nil {
		return fmt.Errorf("the program is not reading its input: %w", err)
	}
	return nil
}

// setVersion has nothing to do for programs.
func (t *stdio) setVersion(string) {}

// close ends the program: its input is closed first, then it is asked to stop, then stopped.
func (t *stdio) close() error {
	t.mu.Lock()
	_ = t.in.Close()
	t.mu.Unlock()
	select {
	case <-t.exited:
		return nil
	case <-time.After(stopWait):
	}
	askToStop(t.cmd)
	select {
	case <-t.exited:
		return nil
	case <-time.After(stopWait):
	}
	stopGroup(t.cmd)
	<-t.exited
	return nil
}

// lastLine returns the last line of text that is not empty, shortened.
func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return clipText(strings.TrimSpace(lines[len(lines)-1]), 300)
}

// clipText shortens text to at most n bytes.
func clipText(text string, n int) string {
	if len(text) <= n {
		return text
	}
	return tidy.Cut(text, n) + "…"
}
