package models

import (
	"fmt"
	"slices"
	"strings"
)

// checkToolCalls bounds a reply's tool calls and gives every call an id.
func checkToolCalls(provider string, calls []ToolCall) ([]ToolCall, error) {
	if len(calls) > maxToolCalls {
		return nil, providerError(CodeBadResponse, provider, "provider returned too many tool calls", 0, nil)
	}
	for i := range calls {
		c := &calls[i]
		if c.Name == "" || len(c.Arguments) > maxArgumentBytes {
			return nil, providerError(CodeBadResponse, provider, "provider returned an invalid tool call", 0, nil)
		}
		if c.ID == "" {
			c.ID = fmt.Sprintf("call_%d", i)
		}
		c.ID = boundedID(c.ID)
		if strings.TrimSpace(c.Arguments) == "" {
			c.Arguments = "{}"
		}
	}
	return calls, nil
}

// cutOff reports whether a reply ran out of room while it was asking for tools.
func cutOff(reason FinishReason, calls []ToolCall) bool {
	return reason == FinishLength && len(calls) > 0
}

// withToolCalls reports tool_calls whenever the model asked for tools, whatever the provider said.
func withToolCalls(reason FinishReason, calls []ToolCall) FinishReason {
	if len(calls) > 0 {
		return FinishToolCalls
	}
	return reason
}

// streamedCalls assembles tool calls that arrive in pieces, keyed by their position.
type streamedCalls struct {
	calls []streamedCall
	size  int
}

// streamedCall is one tool call being assembled.
type streamedCall struct {
	index     int
	id        string
	name      string
	arguments []byte
}

// add appends one piece; the first piece of a call carries its id and name.
func (s *streamedCalls) add(provider string, index int, id, name, arguments string) error {
	s.size += len(arguments)
	if index < 0 || index >= maxToolCalls || s.size > maxArgumentBytes*4 {
		return providerError(CodeBadResponse, provider, "provider streamed an invalid tool call", 0, nil)
	}
	i := slices.IndexFunc(s.calls, func(c streamedCall) bool { return c.index == index })
	if i < 0 {
		s.calls = append(s.calls, streamedCall{index: index})
		i = len(s.calls) - 1
	}
	c := &s.calls[i]
	c.id = firstNonEmpty(c.id, id)
	c.name = firstNonEmpty(c.name, name)
	c.arguments = append(c.arguments, arguments...)
	return nil
}

// list returns the assembled calls in position order.
func (s *streamedCalls) list() []ToolCall {
	slices.SortFunc(s.calls, func(a, b streamedCall) int { return a.index - b.index })
	calls := make([]ToolCall, 0, len(s.calls))
	for _, c := range s.calls {
		calls = append(calls, ToolCall{ID: c.id, Name: c.name, Arguments: string(c.arguments)})
	}
	return calls
}
