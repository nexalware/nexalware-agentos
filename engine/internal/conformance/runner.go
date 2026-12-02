package conformance

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const maxReplyBytes = 128 << 20

// reply is one answer from a runner.
type reply struct {
	ID     int             `json:"id"`
	Result json.RawMessage `json:"result"`
	Error  *runnerError    `json:"error"`
}

// runnerError is a failed call as the SDK reported it.
type runnerError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// runner is a running runner process spoken to in JSON lines.
type runner struct {
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	replies chan []byte
	stderr  *syncBuffer
	nextID  int
	timeout time.Duration
}

// startRunner starts the runner in dir with the engine's address and, if any, its token.
func startRunner(argv []string, dir, address, token string, timeout time.Duration) (*runner, error) {
	argv, err := absolute(argv)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = runnerEnv(address, token)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	r := &runner{cmd: cmd, stdin: stdin, replies: make(chan []byte), stderr: &syncBuffer{}, timeout: timeout}
	cmd.Stderr = r.stderr
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("cannot start the runner %q: %w", strings.Join(argv, " "), err)
	}
	go func() {
		scanner := bufio.NewScanner(stdout)
		scanner.Buffer(make([]byte, 0, 64<<10), maxReplyBytes)
		for scanner.Scan() {
			r.replies <- copyLine(scanner.Bytes())
		}
		close(r.replies)
	}()
	return r, nil
}

// absolute resolves the program and any argument naming an existing file from the current
// directory, since the runner starts in its own empty directory.
func absolute(argv []string) ([]string, error) {
	program, err := exec.LookPath(argv[0])
	if err != nil {
		return nil, fmt.Errorf("cannot find the runner program %q: %w", argv[0], err)
	}
	out := []string{program}
	for _, arg := range argv[1:] {
		if _, statErr := os.Stat(arg); statErr == nil && !filepath.IsAbs(arg) {
			if abs, absErr := filepath.Abs(arg); absErr == nil {
				arg = abs
			}
		}
		out = append(out, arg)
	}
	if !filepath.IsAbs(out[0]) {
		abs, err := filepath.Abs(out[0])
		if err != nil {
			return nil, err
		}
		out[0] = abs
	}
	return out, nil
}

// runnerEnv is the parent environment without engine settings, plus the scenario's.
func runnerEnv(address, token string) []string {
	var env []string
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(entry, "NEXALWARE_ENGINE_") {
			env = append(env, entry)
		}
	}
	env = append(env, "NEXALWARE_ENGINE_ADDRESS="+address)
	if token != "" {
		env = append(env, "NEXALWARE_ENGINE_TOKEN="+token)
	}
	return env
}

// call sends one request and waits for its reply.
func (r *runner) call(action string, params any) (reply, error) {
	r.nextID++
	request, err := json.Marshal(map[string]any{"id": r.nextID, "action": action, "params": params})
	if err != nil {
		return reply{}, err
	}
	if _, err := r.stdin.Write(append(request, '\n')); err != nil {
		return reply{}, fmt.Errorf("the runner stopped reading: %w", err)
	}
	select {
	case line, ok := <-r.replies:
		if !ok {
			return reply{}, errors.New("the runner exited without answering")
		}
		var got reply
		if err := json.Unmarshal(line, &got); err != nil {
			return reply{}, fmt.Errorf("the runner wrote a line that is not a JSON reply: %.200s", line)
		}
		if got.ID != r.nextID {
			return reply{}, fmt.Errorf("the runner answered id %d, want %d", got.ID, r.nextID)
		}
		if got.Error == nil && got.Result == nil {
			return reply{}, errors.New("the runner's reply has neither result nor error")
		}
		return got, nil
	case <-time.After(r.timeout):
		return reply{}, fmt.Errorf("the runner did not answer %s within %s", action, r.timeout)
	}
}

// close ends the runner: closes its input, then kills it if it does not exit.
func (r *runner) close() {
	r.stdin.Close()
	done := make(chan struct{})
	go func() {
		r.cmd.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		r.cmd.Process.Kill()
		<-done
	}
}

// copyLine copies a scanner line, which the scanner reuses.
func copyLine(b []byte) []byte {
	return append([]byte(nil), b...)
}
