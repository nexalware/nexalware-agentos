package tools

import (
	"sync"
	"time"
)

const (
	conversationIdle  = 12 * time.Hour
	mostConversations = 1000
)

// conversation is what the person allowed for the rest of one conversation: every task in it, until
// they leave or start a new one.
//
// Fields:
//
//	grants: What was allowed, by need kind, as in a session.
//	tools: Tools approved for the rest of the conversation, with who approved them.
//	used: When a task of the conversation last started or was allowed something.
type conversation struct {
	grants map[string][]grant
	tools  map[string]string
	used   time.Time
}

// conversations keeps what was allowed in each conversation, in memory only, forgetting those idle for
// conversationIdle and the oldest past mostConversations.
//
// Fields:
//
//	byKey: Each conversation, by agent, user and thread.
type conversations struct {
	mu    sync.Mutex
	byKey map[string]*conversation
}

// join returns the conversation of a thread, made when new, and drops idle ones.
func (c *conversations) join(agent, user, thread string, now time.Time) *conversation {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byKey == nil {
		c.byKey = map[string]*conversation{}
	}
	for key, talk := range c.byKey {
		if now.Sub(talk.used) > conversationIdle {
			delete(c.byKey, key)
		}
	}
	key := agent + "\x00" + user + "\x00" + thread
	talk, ok := c.byKey[key]
	if !ok {
		if len(c.byKey) >= mostConversations {
			c.dropOldest()
		}
		talk = &conversation{grants: map[string][]grant{}, tools: map[string]string{}}
		c.byKey[key] = talk
	}
	talk.used = now
	return talk
}

// dropOldest forgets the conversation used longest ago; c.mu is held.
func (c *conversations) dropOldest() {
	var oldest string
	var when time.Time
	for key, talk := range c.byKey {
		if oldest == "" || talk.used.Before(when) {
			oldest, when = key, talk.used
		}
	}
	delete(c.byKey, oldest)
}

// grants copies what the conversation allowed so far.
func (c *conversations) grants(talk *conversation) map[string][]grant {
	c.mu.Lock()
	defer c.mu.Unlock()
	copied := make(map[string][]grant, len(talk.grants))
	for kind, list := range talk.grants {
		copied[kind] = append([]grant(nil), list...)
	}
	return copied
}

// keep adds what was allowed to the conversation.
func (c *conversations) keep(talk *conversation, kind string, g grant) {
	c.mu.Lock()
	defer c.mu.Unlock()
	talk.grants[kind] = append(talk.grants[kind], g)
	talk.used = time.Now()
}

// JoinConversation makes what the person allows for the rest of this task last for every later task of
// the same conversation (thread) too, and allows what they allowed in it before.
func (s *Session) JoinConversation(user, thread string) {
	if thread == "" || s.module == nil {
		return
	}
	talk := s.module.talks.join(s.agent, user, thread, time.Now())
	earlier := s.module.talks.grants(talk)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.talk = talk
	for kind, list := range earlier {
		s.granted[kind] = append(s.granted[kind], list...)
	}
}

// InConversation reports whether answers for the rest of the task last for the whole conversation.
func (s *Session) InConversation() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.talk != nil
}

// ToolApproved returns who approved a tool for the rest of the conversation, if anyone did.
func (s *Session) ToolApproved(tool string) (string, bool) {
	s.mu.Lock()
	talk := s.talk
	s.mu.Unlock()
	if talk == nil {
		return "", false
	}
	s.module.talks.mu.Lock()
	defer s.module.talks.mu.Unlock()
	by, ok := talk.tools[tool]
	return by, ok
}

// ApproveTool approves a tool for the rest of the conversation.
func (s *Session) ApproveTool(tool, by string) {
	s.mu.Lock()
	talk := s.talk
	s.mu.Unlock()
	if talk == nil {
		return
	}
	s.module.talks.mu.Lock()
	defer s.module.talks.mu.Unlock()
	talk.tools[tool] = by
	talk.used = time.Now()
}
