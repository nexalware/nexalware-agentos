package driverhost

import (
	"bytes"
	"log/slog"
	"sync"
)

const maxOutputLine = 1024

// lineLogger writes a driver's output to the engine log, one bounded line per entry.
type lineLogger struct {
	log    *slog.Logger
	stream string
	mu     sync.Mutex
	buf    []byte
}

// Write logs each complete line and keeps the rest until more arrives.
func (l *lineLogger) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			if len(l.buf) > maxOutputLine {
				l.emit(l.buf)
				l.buf = l.buf[:0]
			}
			return len(p), nil
		}
		l.emit(l.buf[:i])
		l.buf = l.buf[i+1:]
	}
}

// emit logs one line, cut to the limit.
func (l *lineLogger) emit(line []byte) {
	line = bytes.TrimRight(line, "\r")
	if len(line) == 0 {
		return
	}
	l.log.Info("driver output", "stream", l.stream, "line", clean(string(line), maxOutputLine))
}
