// Package models routes chat requests across AI providers.
package models

import (
	"encoding/json"
	"strings"

	"github.com/nexalware/nexalware-agentos/engine/internal/tidy"
)

// Role is the author of a message.
type Role string

// Message roles.
const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleTool      Role = "tool"
)

// Tool-call bounds that keep a misbehaving model from bloating a run.
const (
	maxToolCalls     = 64
	maxArgumentBytes = 1 << 20
)

// ToolDef is a tool offered to the model.
//
// Fields:
//
//	Parameters: JSON Schema of the arguments, an object.
type ToolDef struct {
	Name        string
	Description string
	Parameters  json.RawMessage
}

// ToolCall is the model's request to run one tool.
//
// Fields:
//
//	Arguments: JSON text as the model wrote it; checked by the agent loop, not here.
type ToolCall struct {
	ID        string
	Name      string
	Arguments string
}

// Image is an inline image whose bytes and size have been validated.
type Image struct {
	MediaType string
	Data      []byte
	Width     int
	Height    int
}

// Part is one piece of a message: text, or an image.
type Part struct {
	Text  string
	Image *Image
}

// Message is one message of a conversation.
//
// Fields:
//
//	ToolCalls: Assistant messages only: the tools the model asked to run.
//	ToolCallID, IsError: Tool messages only: which call this result answers, and whether it failed.
type Message struct {
	Role       Role
	Parts      []Part
	ToolCalls  []ToolCall
	ToolCallID string
	IsError    bool
}

// Text joins the message's text parts with blank lines.
func (m Message) Text() string {
	texts := make([]string, 0, len(m.Parts))
	for _, p := range m.Parts {
		if p.Image == nil {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n\n")
}

// HasImages reports whether the message contains any image.
func (m Message) HasImages() bool {
	for _, p := range m.Parts {
		if p.Image != nil {
			return true
		}
	}
	return false
}

// Request is one provider call, with the provider-native model name.
type Request struct {
	Model       string
	Messages    []Message
	MaxTokens   *int
	Temperature *float64
	Stop        []string
	Tools       []ToolDef
	WebSearch   bool
	Thinking    Thinking
}

// FinishReason says why generation stopped.
type FinishReason string

// Finish reasons every provider maps to.
const (
	FinishStop          FinishReason = "stop"
	FinishLength        FinishReason = "length"
	FinishContentFilter FinishReason = "content_filter"
	FinishOther         FinishReason = "other"
	FinishToolCalls     FinishReason = "tool_calls"
)

// Usage counts tokens.
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
	WebSearches      int64
}

// Completion is a provider's whole reply.
//
// Fields:
//
//	CutOff: The reply reached the most it may be while writing its tool calls, so the last call's
//	arguments are probably cut short.
type Completion struct {
	Text         string
	ToolCalls    []ToolCall
	FinishReason FinishReason
	CutOff       bool
	Usage        Usage
	ResponseID   string
	Model        string
	Sources      []Source
}

// Source is a web page a model found with its own web search.
//
// Fields:
//
//	Age: How old the page is, as the provider says it, e.g. "2 days ago"; may be empty.
type Source struct {
	URL   string
	Title string
	Age   string
}

// Event is a streamed piece of text, or the finished reply; tool calls arrive whole in End. An event
// with neither says only that the provider has started its reply: it ends the wait for a first
// answer, so a long tool call that streams no text is not taken for a provider that never answered.
// The service never passes it on.
type Event struct {
	Text string
	End  *Completion
}

// boundedID caps an identifier from a provider so a misbehaving one cannot bloat records.
func boundedID(s string) string {
	return tidy.Cut(s, 256)
}
