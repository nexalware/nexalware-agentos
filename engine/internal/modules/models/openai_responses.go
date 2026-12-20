package models

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"iter"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

const (
	// keptThoughts is how many replies' thinking is kept to send back with their tool results.
	keptThoughts = 2000
	// leastOutputTokens is the smallest max_output_tokens the Responses API accepts.
	leastOutputTokens = 16
)

// OpenAIResponses is the adapter for OpenAI's Responses API, which its newer models need for tools.
// Speech, and requests with stop sequences, which that API does not have, keep the older formats.
type OpenAIResponses struct {
	*OpenAIAudio
	endpoint string
	thoughts thoughts
}

// NewOpenAIResponses builds the adapter.
func NewOpenAIResponses(cfg ProviderConfig, client *http.Client) *OpenAIResponses {
	chat := NewOpenAI(cfg, client, cfg.MaxTokensField)
	return &OpenAIResponses{OpenAIAudio: WithAudio(chat), endpoint: chat.baseURL + "/responses"}
}

// hasResponses reports whether an address is OpenAI's own; servers that copy its API rarely have Responses.
func hasResponses(baseURL string) bool {
	u, err := url.Parse(baseURL)
	return err == nil && (u.Hostname() == "api.openai.com" || strings.HasSuffix(u.Hostname(), ".api.openai.com"))
}

// Complete runs one chat completion.
func (p *OpenAIResponses) Complete(ctx context.Context, req Request) (Completion, error) {
	if len(req.Stop) > 0 {
		return p.OpenAIAudio.Complete(ctx, req)
	}
	body, err := postJSON(ctx, p.client, p.name, p.endpoint, p.headers, p.payload(req))
	if err != nil {
		return Completion{}, err
	}
	var parsed responsesReply
	if err := json.Unmarshal(body, &parsed); err != nil {
		return Completion{}, providerError(CodeBadResponse, p.name, "provider returned an invalid response", 0, err)
	}
	return p.completion(req.Model, parsed)
}

// Stream runs one chat completion as a stream.
func (p *OpenAIResponses) Stream(ctx context.Context, req Request) iter.Seq2[Event, error] {
	if len(req.Stop) > 0 {
		return p.OpenAIAudio.Stream(ctx, req)
	}
	return func(yield func(Event, error) bool) {
		payload := p.payload(req)
		payload["stream"] = true
		started := false
		for data, err := range streamSSE(ctx, p.client, p.name, p.endpoint, p.headers, payload) {
			if err != nil {
				yield(Event{}, err)
				return
			}
			var event responsesEvent
			if err := json.Unmarshal([]byte(data), &event); err != nil {
				yield(Event{}, providerError(CodeBadResponse, p.name, "provider returned an invalid stream", 0, err))
				return
			}
			switch event.Type {
			case "error":
				yield(Event{}, p.failure(responsesFailure{Code: event.Code, Message: event.Message}))
				return
			case "response.completed", "response.incomplete", "response.failed":
				end, err := p.completion(req.Model, event.Response)
				if err != nil {
					yield(Event{}, err)
					return
				}
				end.Text = ""
				yield(Event{End: &end}, nil)
				return
			}
			if !started {
				started = true
				if !yield(Event{}, nil) {
					return
				}
			}
			if event.Type != "response.output_text.delta" && event.Type != "response.refusal.delta" {
				continue
			}
			if event.Delta != "" && !yield(Event{Text: event.Delta}, nil) {
				return
			}
		}
		yield(Event{}, providerError(CodeBadResponse, p.name, "provider stream ended early", 0, nil))
	}
}

// payload builds the upstream request body. Nothing is stored at OpenAI.
func (p *OpenAIResponses) payload(req Request) map[string]any {
	input := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		input = append(input, p.items(req.Model, m)...)
	}
	payload := map[string]any{
		"model": req.Model, "input": input, "store": false, "include": []string{"reasoning.encrypted_content"},
	}
	if len(req.Tools) > 0 {
		tools := make([]map[string]any, 0, len(req.Tools))
		for _, t := range req.Tools {
			tools = append(tools, map[string]any{
				"type": "function", "name": t.Name, "description": t.Description, "parameters": t.Parameters, "strict": false,
			})
		}
		payload["tools"] = tools
	}
	if req.Thinking != "" {
		payload["reasoning"] = map[string]any{"effort": string(req.Thinking)}
	}
	if req.MaxTokens != nil {
		payload["max_output_tokens"] = max(*req.MaxTokens, leastOutputTokens)
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	return payload
}

// items converts one message; a reply's tool calls go after the thinking that led to them.
func (p *OpenAIResponses) items(model string, m Message) []map[string]any {
	if m.Role == RoleTool {
		return []map[string]any{{"type": "function_call_output", "call_id": m.ToolCallID, "output": m.Text()}}
	}
	var items []map[string]any
	if len(m.ToolCalls) > 0 {
		for _, thought := range p.thoughts.of(model, m.ToolCalls[0].ID) {
			items = append(items, map[string]any{
				"type": "reasoning", "id": thought.ID, "summary": []any{}, "encrypted_content": thought.Encrypted,
			})
		}
	}
	if len(m.ToolCalls) == 0 || m.Text() != "" {
		items = append(items, map[string]any{"role": string(m.Role), "content": responsesContent(m)})
	}
	for _, c := range m.ToolCalls {
		items = append(items, map[string]any{"type": "function_call", "call_id": c.ID, "name": c.Name, "arguments": c.Arguments})
	}
	return items
}

// responsesContent sends text-only messages as a string, others as text and image parts.
func responsesContent(m Message) any {
	if !m.HasImages() {
		return m.Text()
	}
	parts := make([]map[string]any, 0, len(m.Parts))
	for _, part := range m.Parts {
		if part.Image == nil {
			parts = append(parts, map[string]any{"type": "input_text", "text": part.Text})
			continue
		}
		address := "data:" + part.Image.MediaType + ";base64," + base64.StdEncoding.EncodeToString(part.Image.Data)
		parts = append(parts, map[string]any{"type": "input_image", "image_url": address})
	}
	return parts
}

// completion reads a finished reply and keeps its thinking for the next request.
func (p *OpenAIResponses) completion(model string, r responsesReply) (Completion, error) {
	if r.Error != nil || r.Status == "failed" {
		return Completion{}, p.failure(deref(r.Error))
	}
	u := r.Usage
	if u == nil || u.InputTokens < 0 || u.OutputTokens < 0 {
		return Completion{}, providerError(CodeBadResponse, p.name, "provider returned an invalid response", 0, nil)
	}
	var text strings.Builder
	var calls []ToolCall
	var thinking []thought
	for _, item := range r.Output {
		switch item.Type {
		case "message":
			for _, c := range item.Content {
				text.WriteString(c.Text + c.Refusal)
			}
		case "function_call":
			calls = append(calls, ToolCall{ID: item.CallID, Name: item.Name, Arguments: item.Arguments})
		case "reasoning":
			if item.Encrypted != "" {
				thinking = append(thinking, thought{ID: item.ID, Encrypted: item.Encrypted})
			}
		}
	}
	calls, err := checkToolCalls(p.name, calls)
	if err != nil {
		return Completion{}, err
	}
	if len(calls) > 0 && len(thinking) > 0 {
		p.thoughts.keep(model, calls[0].ID, thinking)
	}
	finish := FinishStop
	if r.Status == "incomplete" {
		finish = FinishOther
		switch r.Incomplete.Reason {
		case "max_output_tokens":
			finish = FinishLength
		case "content_filter":
			finish = FinishContentFilter
		}
	}
	return Completion{
		Text:         text.String(),
		ToolCalls:    calls,
		FinishReason: withToolCalls(finish, calls),
		CutOff:       cutOff(finish, calls),
		Usage: Usage{
			InputTokens: u.InputTokens, OutputTokens: u.OutputTokens,
			CacheReadTokens: u.Details.Cached, CacheWriteTokens: u.Details.CacheWrite,
		},
		ResponseID: boundedID(r.ID),
		Model:      boundedID(r.Model),
	}, nil
}

// failure turns an error inside a reply into a provider error.
func (p *OpenAIResponses) failure(f responsesFailure) error {
	code := CodeUnavailable
	if f.Code == "rate_limit_exceeded" {
		code = CodeRateLimited
	}
	e := providerError(code, p.name, "provider failed while answering", 0, nil)
	e.Detail = firstNonEmpty(f.Message, f.Code)
	return e
}

// thought is one piece of a model's thinking, encrypted by OpenAI so only its models can read it.
type thought struct {
	ID        string
	Encrypted string
}

// thoughts remembers the newest replies' thinking in memory, by model and first tool call.
type thoughts struct {
	mu    sync.Mutex
	kept  map[string][]thought
	order []string
}

// keep remembers a reply's thinking and forgets the oldest past the limit.
func (t *thoughts) keep(model, callID string, thinking []thought) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.kept == nil {
		t.kept = map[string][]thought{}
	}
	key := model + " " + callID
	if _, known := t.kept[key]; !known {
		t.order = append(t.order, key)
	}
	t.kept[key] = thinking
	if len(t.order) > keptThoughts {
		delete(t.kept, t.order[0])
		t.order = t.order[1:]
	}
}

// of returns the thinking that led to a tool call, if it is still remembered.
func (t *thoughts) of(model, callID string) []thought {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.kept[model+" "+callID]
}

// responsesReply is the part of a Responses reply the engine reads.
type responsesReply struct {
	ID         string            `json:"id"`
	Model      string            `json:"model"`
	Status     string            `json:"status"`
	Error      *responsesFailure `json:"error"`
	Incomplete struct {
		Reason string `json:"reason"`
	} `json:"incomplete_details"`
	Output []struct {
		Type      string `json:"type"`
		ID        string `json:"id"`
		CallID    string `json:"call_id"`
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
		Encrypted string `json:"encrypted_content"`
		Content   []struct {
			Text    string `json:"text"`
			Refusal string `json:"refusal"`
		} `json:"content"`
	} `json:"output"`
	Usage *struct {
		InputTokens  int64 `json:"input_tokens"`
		OutputTokens int64 `json:"output_tokens"`
		Details      struct {
			Cached     int64 `json:"cached_tokens"`
			CacheWrite int64 `json:"cache_write_tokens"`
		} `json:"input_tokens_details"`
	} `json:"usage"`
}

// responsesFailure is the error inside a reply or a stream.
type responsesFailure struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// responsesEvent is one event of a Responses stream.
type responsesEvent struct {
	Type     string         `json:"type"`
	Delta    string         `json:"delta"`
	Code     string         `json:"code"`
	Message  string         `json:"message"`
	Response responsesReply `json:"response"`
}
