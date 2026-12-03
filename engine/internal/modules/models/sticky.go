package models

import (
	"sync"
	"time"
)

const (
	stickyIdle       = time.Hour
	maxStickyThreads = 10_000
)

// stickyVoices remembers the voice each conversation switched to, so a conversation keeps one voice.
type stickyVoices struct {
	mu       sync.Mutex
	byThread map[string]stickyVoice
	idle     time.Duration
	now      func() time.Time
}

// stickyVoice is a conversation's voice and when it is forgotten.
type stickyVoice struct {
	choice VoiceChoice
	until  time.Time
}

// newStickyVoices forgets a conversation's voice after idle without speech.
func newStickyVoices(idle time.Duration) *stickyVoices {
	return &stickyVoices{byThread: map[string]stickyVoice{}, idle: idle, now: time.Now}
}

// get returns the voice a conversation switched to, if it is still active.
func (s *stickyVoices) get(thread string) (VoiceChoice, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.byThread[thread]
	if !ok || !s.now().Before(v.until) {
		delete(s.byThread, thread)
		return VoiceChoice{}, false
	}
	return v.choice, true
}

// set keeps a conversation on a voice until it has been idle for s.idle.
func (s *stickyVoices) set(thread string, choice VoiceChoice) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	if _, known := s.byThread[thread]; !known && len(s.byThread) >= maxStickyThreads {
		for t, v := range s.byThread {
			if !now.Before(v.until) {
				delete(s.byThread, t)
			}
		}
		if len(s.byThread) >= maxStickyThreads {
			return
		}
	}
	s.byThread[thread] = stickyVoice{choice: choice, until: now.Add(s.idle)}
}
