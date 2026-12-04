package tools

import (
	"path/filepath"
	"testing"
	"time"
)

func TestAYesLastsTheWholeConversationAndNoFurther(t *testing.T) {
	m := NewModule()
	m.dataDir = filepath.Join(t.TempDir(), ".nexalware")
	open := func(agent, user, thread string) *Session {
		s, err := m.Open(t.TempDir(), agent)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		s.JoinConversation(user, thread)
		return s
	}
	internet := []Need{{Kind: NeedNetwork, Place: "internet"}}

	first := open("worker", "ada", "chat-1")
	first.Grant(internet)
	first.ApproveTool("send_report", "terminal")

	next := open("worker", "ada", "chat-1")
	if len(next.Missing(internet)) != 0 || !next.InConversation() {
		t.Error("the next task of the conversation asked again")
	}
	if by, ok := next.ToolApproved("send_report"); !ok || by != "terminal" {
		t.Errorf("a tool approved in the conversation was not: %q %v", by, ok)
	}
	for name, s := range map[string]*Session{
		"another conversation": open("worker", "ada", "chat-2"),
		"another user":         open("worker", "bo", "chat-1"),
		"another agent":        open("helper", "ada", "chat-1"),
	} {
		if len(s.Missing(internet)) != 1 {
			t.Errorf("%s was allowed too", name)
		}
		if _, ok := s.ToolApproved("send_report"); ok {
			t.Errorf("%s had the tool approved", name)
		}
	}
	alone, err := m.Open(t.TempDir(), "worker")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(alone.Close)
	alone.JoinConversation("ada", "")
	if alone.InConversation() || len(alone.Missing(internet)) != 1 {
		t.Error("a task without a thread joined a conversation")
	}
}

func TestIdleAndExtraConversationsAreForgotten(t *testing.T) {
	var c conversations
	now := time.Now()
	old := c.join("worker", "ada", "old", now.Add(-conversationIdle-time.Minute))
	c.keep(old, NeedNetwork, grant{place: "internet"})
	old.used = now.Add(-conversationIdle - time.Minute)
	c.join("worker", "ada", "new", now)
	if _, ok := c.byKey["worker\x00ada\x00old"]; ok {
		t.Error("an idle conversation was kept")
	}
	for i := range mostConversations + 5 {
		c.join("worker", "ada", time.Duration(i).String(), now.Add(time.Duration(i)*time.Second))
	}
	if len(c.byKey) > mostConversations {
		t.Errorf("%d conversations were kept", len(c.byKey))
	}
}
