package tools

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	longestRecording = 3600
	stopGrace        = 20 * time.Second
	startCheck       = 2 * time.Second
)

// recording is one screen recording going on in the background, kept by the toolbox so it outlives the
// task that started it.
//
// Fields:
//
//	id: How the agent names it, e.g. "rec-1".
//	agent: The agent that started it; only that agent sees and stops it.
//	shown: Where the video is saved, as the person sees it, e.g. ~/demo.mov.
//	real: Where the video is saved.
//	seconds: How long it records unless stopped sooner.
//	started: When it started.
//	cmd: The recording program.
//	stdin: Writes to the program, which ffmpeg reads q from to stop.
//	done: Closed when the program has ended.
//	output: What the program printed, to explain a failure.
//	ended: When the program ended.
//	told: The agent was told how it ended, so later tasks are not told again.
//	stopper: Stops the program once, however many times stop is asked for.
type recording struct {
	id      string
	agent   string
	shown   string
	real    string
	seconds int
	started time.Time
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	done    chan struct{}
	output  bytes.Buffer
	ended   time.Time
	told    bool
	stopper sync.Once
}

// recordings are the screen recordings of every agent.
//
// Fields:
//
//	byID: Each recording, by its id.
//	next: The number of the next recording.
type recordings struct {
	mu   sync.Mutex
	byID map[string]*recording
	next int
}

// recordingArgs is the program that records the screen into file until it is stopped, or for seconds
// where the program stops itself cleanly, on this computer.
var recordingArgs = recordingProgram

// recordingProgram is the recording program of this computer.
func recordingProgram(seconds int, file string) ([]string, error) {
	if runtime.GOOS == "darwin" {
		return []string{"screencapture", "-x", "-v", file}, nil
	}
	return recordCommand(seconds, file)
}

// start runs the recording program in the background and stops it after its seconds.
func (r *recordings) start(agent, shown, real string, seconds int, args []string) (*recording, error) {
	cmd := exec.Command(args[0], args[1:]...)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	rec := &recording{agent: agent, shown: shown, real: real, seconds: seconds, cmd: cmd, stdin: stdin, done: make(chan struct{})}
	out := &lockedWriter{w: &rec.output}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("the screen recording could not start: %v", err)
	}
	rec.started = time.Now()
	r.mu.Lock()
	if r.byID == nil {
		r.byID = map[string]*recording{}
	}
	r.next++
	rec.id = fmt.Sprintf("rec-%d", r.next)
	r.byID[rec.id] = rec
	r.mu.Unlock()
	go func() {
		_ = cmd.Wait()
		r.mu.Lock()
		rec.ended = time.Now()
		r.mu.Unlock()
		close(rec.done)
	}()
	go func() {
		select {
		case <-time.After(time.Duration(seconds) * time.Second):
			rec.stop()
		case <-rec.done:
		}
	}()
	return rec, nil
}

// stop asks the recording program to finish and save the video, and ends it if it does not.
func (rec *recording) stop() {
	rec.stopper.Do(func() {
		select {
		case <-rec.done:
			return
		default:
		}
		if strings.Contains(rec.cmd.Path, "ffmpeg") {
			_, _ = io.WriteString(rec.stdin, "q")
		} else if rec.cmd.Process != nil {
			_ = rec.cmd.Process.Signal(syscall.SIGINT)
		}
		select {
		case <-rec.done:
		case <-time.After(stopGrace):
			if rec.cmd.Process != nil {
				_ = rec.cmd.Process.Kill()
			}
		}
		_ = rec.stdin.Close()
	})
}

// running reports whether the recording program is still going.
func (rec *recording) running() bool {
	select {
	case <-rec.done:
		return false
	default:
		return true
	}
}

// saved returns the video's size, or why there is none.
func (rec *recording) saved() (int64, error) {
	info, err := os.Stat(rec.real)
	if err != nil || info.Size() == 0 {
		reason := strings.TrimSpace(rec.output.String())
		if reason == "" {
			reason = "the recording program saved nothing"
		}
		return 0, errors.New(clip(reason, 300))
	}
	return info.Size(), nil
}

// of lists an agent's recordings, oldest first.
func (r *recordings) of(agent string) []*recording {
	r.mu.Lock()
	defer r.mu.Unlock()
	var list []*recording
	for _, rec := range r.byID {
		if rec.agent == agent {
			list = append(list, rec)
		}
	}
	slices.SortFunc(list, func(a, b *recording) int { return a.started.Compare(b.started) })
	return list
}

// stopAll stops every recording, when the engine stops.
func (r *recordings) stopAll() {
	r.mu.Lock()
	all := make([]*recording, 0, len(r.byID))
	for _, rec := range r.byID {
		all = append(all, rec)
	}
	r.mu.Unlock()
	var wg sync.WaitGroup
	for _, rec := range all {
		wg.Go(rec.stop)
	}
	wg.Wait()
}

// describeRecordings tells the model about the agent's recordings: those going on, and those that ended
// since it was last told, once.
func (s *Session) describeRecordings() string {
	if s.module == nil {
		return ""
	}
	var lines []string
	for _, rec := range s.module.records.of(s.agent) {
		if rec.running() {
			left := max(rec.seconds-int(time.Since(rec.started).Seconds()), 0)
			lines = append(lines, fmt.Sprintf("- Screen recording %s is going on in the background, saving to %s; it stops by itself in about %d seconds, or sooner with stop_recording",
				rec.id, s.tilde(rec.shown), left))
			continue
		}
		s.module.records.mu.Lock()
		told := rec.told
		rec.told = true
		s.module.records.mu.Unlock()
		if told {
			continue
		}
		if size, err := rec.saved(); err == nil {
			lines = append(lines, fmt.Sprintf("- Screen recording %s has finished and is saved at %s (%s); tell the person if they have not heard", rec.id, s.tilde(rec.shown), size64(size)))
		} else {
			lines = append(lines, fmt.Sprintf("- Screen recording %s did not save a video: %s", rec.id, err))
		}
	}
	return strings.Join(lines, "\n")
}

// size64 writes a file size in words.
func size64(n int64) string {
	if n < 1<<20 {
		return fmt.Sprintf("%d KB", max(n>>10, 1))
	}
	return size(uint64(n))
}

// lockedWriter lets two goroutines write to one buffer.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

// Write writes p under the lock.
func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
