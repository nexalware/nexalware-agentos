// Package models routes chat requests across AI providers.
package models

import "strings"

// Role is the author of a message.
type Role string

// Message roles.
const (
	RoleSystem    Role = "system"
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
)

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
type Message struct {
	Role  Role
	Parts []Part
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
}

// FinishReason says why generation stopped.
type FinishReason string

// Finish reasons every provider maps to.
const (
	FinishStop          FinishReason = "stop"
	FinishLength        FinishReason = "length"
	FinishContentFilter FinishReason = "content_filter"
	FinishOther         FinishReason = "other"
)

// Usage counts tokens.
type Usage struct {
	InputTokens      int64
	OutputTokens     int64
	CacheReadTokens  int64
	CacheWriteTokens int64
}

// Completion is a provider's whole reply.
type Completion struct {
	Text         string
	FinishReason FinishReason
	Usage        Usage
	ResponseID   string
	Model        string
}

// Event is a streamed piece of text, or the finished reply.
type Event struct {
	Text string
	End  *Completion
}

// boundedID caps an identifier from a provider so a misbehaving one cannot bloat records.
func boundedID(s string) string {
	const limit = 256
	if len(s) > limit {
		return s[:limit]
	}
	return s
}
