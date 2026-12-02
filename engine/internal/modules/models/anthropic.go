package models

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"iter"
	"net/http"
	"strings"
)

// AnthropicVersion is the pinned Messages API version.
const AnthropicVersion = "2026-10-21"

var anthropicStopReasons = map[string]FinishReason{
	"end_turn":                      FinishStop,
	"stop_sequence":                 FinishStop,
	"max_tokens":                    FinishLength,
	"model_context_window_exceeded": FinishLength,
	"refusal":                       FinishContentFilter,
}

var anthropicStreamErrors = map[string]Code{
	"overloaded_error":      CodeUnavailable,
	"api_error":             CodeUnavailable,
	"rate_limit_error":      CodeRateLimited,
	"authentication_error":  CodeAuthFailed,
	"permission_error":      CodeAuthFailed,
	"invalid_request_error": CodeRejected,
}

var ephemeralCache = map[string]any{"type": "ephemeral"}

// Anthropic is the adapter for the Anthropic Messages API.
type Anthropic struct {
	name             string
	endpoint         string
	headers          http.Header
	client           *http.Client
	defaultMaxTokens int
}

// NewAnthropic builds the adapter.
func NewAnthropic(cfg ProviderConfig, client *http.Client) *Anthropic {
	headers := http.Header{}
	headers.Set("x-api-key", cfg.APIKey)
	headers.Set("anthropic-version", AnthropicVersion)
	maxTokens := cfg.DefaultMaxTokens
	if maxTokens == 0 {
		maxTokens = 8192
	}
	return &Anthropic{
		name:             cfg.Name,
		endpoint:         strings.TrimRight(cfg.BaseURL, "/") + "/messages",
		headers:          headers,
		client:           client,
		defaultMaxTokens: maxTokens,
	}
}

// Name returns the provider prefix.
func (p *Anthropic) Name() string {
	return p.name
}

// Complete runs one chat completion.
func (p *Anthropic) Complete(ctx context.Context, req Request) (Completion, error) {
	payload, err := p.payload(req)
	if err != nil {
		return Completion{}, err
	}
	body, err := postJSON(ctx, p.client, p.name, p.endpoint, p.headers, payload)
	if err != nil {
		return Completion{}, err
	}
	var parsed anthropicResponse
	if err := json.Unmarshal(body, &parsed); err != nil || parsed.Usage == nil || parsed.Content == nil {
		return Completion{}, providerError(CodeBadResponse, p.name, "provider returned an invalid response", 0, err)
	}
	var text strings.Builder
	for _, block := range parsed.Content {
		if block.Type == "text" {
			text.WriteString(block.Text)
		}
	}
	return Completion{
		Text:         text.String(),
		FinishReason: anthropicFinish(parsed.StopReason),
		Usage:        parsed.Usage.normalised(),
		ResponseID:   boundedID(parsed.ID),
		Model:        boundedID(parsed.Model),
	}, nil
}

// Stream runs one chat completion as a stream.
func (p *Anthropic) Stream(ctx context.Context, req Request) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		payload, err := p.payload(req)
		if err != nil {
			yield(Event{}, err)
			return
		}
		payload["stream"] = true
		var usage anthropicUsage
		var stopReason, responseID, model string
		for data, err := range streamSSE(ctx, p.client, p.name, p.endpoint, p.headers, payload) {
			if err != nil {
				yield(Event{}, err)
				return
			}
			var event anthropicEvent
			if err := json.Unmarshal([]byte(data), &event); err != nil {
				yield(Event{}, providerError(CodeBadResponse, p.name, "provider returned an invalid stream", 0, err))
				return
			}
			switch event.Type {
			case "message_start":
				if event.Message != nil {
					responseID, model = event.Message.ID, event.Message.Model
					usage.merge(event.Message.Usage)
				}
			case "content_block_delta":
				if event.Delta != nil && event.Delta.Type == "text_delta" && event.Delta.Text != "" {
					if !yield(Event{Text: event.Delta.Text}, nil) {
						return
					}
				}
			case "message_delta":
				if event.Delta != nil && event.Delta.StopReason != "" {
					stopReason = event.Delta.StopReason
				}
				usage.merge(event.Usage)
			case "error":
				code, ok := anthropicStreamErrors[event.errorType()]
				if !ok {
					code = CodeUnavailable
				}
				yield(Event{}, providerError(code, p.name, "provider reported an error during the stream", 0, nil))
				return
			}
			if event.Type == "message_stop" {
				break
			}
		}
		if stopReason == "" {
			yield(Event{}, providerError(CodeBadResponse, p.name, "provider stream ended early", 0, nil))
			return
		}
		yield(Event{End: &Completion{
			FinishReason: anthropicFinish(stopReason),
			Usage:        usage.normalised(),
			ResponseID:   boundedID(responseID),
			Model:        boundedID(model),
		}}, nil)
	}
}

// payload builds the Messages API body.
func (p *Anthropic) payload(req Request) (map[string]any, error) {
	system, turns, err := p.splitConversation(req.Messages)
	if err != nil {
		return nil, err
	}
	maxTokens := p.defaultMaxTokens
	if req.MaxTokens != nil {
		maxTokens = *req.MaxTokens
	}
	payload := map[string]any{
		"model":         req.Model,
		"max_tokens":    maxTokens,
		"messages":      turns,
		"cache_control": ephemeralCache,
	}
	if system != "" {
		payload["system"] = []map[string]any{{"type": "text", "text": system, "cache_control": ephemeralCache}}
	}
	if len(req.Stop) > 0 {
		payload["stop_sequences"] = req.Stop
	}
	return payload, nil
}

// splitConversation moves system text to the top-level prompt and merges same-role turns.
func (p *Anthropic) splitConversation(messages []Message) (string, []map[string]any, error) {
	var system []string
	var turns []map[string]any
	for _, m := range messages {
		if m.Role == RoleSystem {
			system = append(system, m.Text())
			continue
		}
		content := anthropicContent(m)
		if n := len(turns); n > 0 && turns[n-1]["role"] == string(m.Role) {
			turns[n-1]["content"] = joinContent(turns[n-1]["content"], content)
			continue
		}
		turns = append(turns, map[string]any{"role": string(m.Role), "content": content})
	}
	if len(turns) == 0 || turns[0]["role"] != string(RoleUser) || turns[len(turns)-1]["role"] != string(RoleUser) {
		return "", nil, providerError(CodeRejected, p.name, "conversation must start and end with a user message", 0, nil)
	}
	return strings.Join(system, "\n\n"), turns, nil
}

// anthropicContent sends text-only messages as a string and others as blocks.
func anthropicContent(m Message) any {
	if !m.HasImages() {
		return m.Text()
	}
	return anthropicBlocks(m.Parts)
}

// anthropicBlocks converts parts to text and base64 image blocks.
func anthropicBlocks(parts []Part) []map[string]any {
	blocks := make([]map[string]any, 0, len(parts))
	for _, part := range parts {
		if part.Image == nil {
			blocks = append(blocks, map[string]any{"type": "text", "text": part.Text})
			continue
		}
		blocks = append(blocks, map[string]any{"type": "image", "source": map[string]any{
			"type":       "base64",
			"media_type": part.Image.MediaType,
			"data":       base64.StdEncoding.EncodeToString(part.Image.Data),
		}})
	}
	return blocks
}

// joinContent appends a message to the previous turn of the same role.
func joinContent(current, addition any) any {
	a, aText := current.(string)
	b, bText := addition.(string)
	if aText && bText {
		return a + "\n\n" + b
	}
	return append(asBlocks(current), asBlocks(addition)...)
}

// asBlocks turns text into one text block and passes blocks through.
func asBlocks(content any) []map[string]any {
	if text, ok := content.(string); ok {
		return []map[string]any{{"type": "text", "text": text}}
	}
	return content.([]map[string]any)
}

// anthropicFinish maps a stop reason; unknown ones become "other".
func anthropicFinish(reason string) FinishReason {
	if mapped, ok := anthropicStopReasons[reason]; ok {
		return mapped
	}
	return FinishOther
}

// anthropicUsage is a usage object; stream events repeat earlier fields.
type anthropicUsage struct {
	InputTokens      *int64 `json:"input_tokens"`
	OutputTokens     *int64 `json:"output_tokens"`
	CacheWriteTokens *int64 `json:"cache_creation_input_tokens"`
	CacheReadTokens  *int64 `json:"cache_read_input_tokens"`
}

// merge overlays the fields a later stream event reports.
func (u *anthropicUsage) merge(update *anthropicUsage) {
	if update == nil {
		return
	}
	u.InputTokens = overlay(u.InputTokens, update.InputTokens)
	u.OutputTokens = overlay(u.OutputTokens, update.OutputTokens)
	u.CacheWriteTokens = overlay(u.CacheWriteTokens, update.CacheWriteTokens)
	u.CacheReadTokens = overlay(u.CacheReadTokens, update.CacheReadTokens)
}

// overlay returns next when the newer event reported a value, else current.
func overlay(current, next *int64) *int64 {
	if next != nil {
		return next
	}
	return current
}

// normalised adds cache tokens back, since Anthropic reports only uncached input.
func (u *anthropicUsage) normalised() Usage {
	read, write := deref(u.CacheReadTokens), deref(u.CacheWriteTokens)
	return Usage{
		InputTokens:      deref(u.InputTokens) + read + write,
		OutputTokens:     deref(u.OutputTokens),
		CacheReadTokens:  read,
		CacheWriteTokens: write,
	}
}

// anthropicResponse is the subset of a Messages API reply the engine reads.
type anthropicResponse struct {
	ID         string `json:"id"`
	Model      string `json:"model"`
	StopReason string `json:"stop_reason"`
	Content    []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"content"`
	Usage *anthropicUsage `json:"usage"`
}

// anthropicEvent is one stream event; unknown types are ignored.
type anthropicEvent struct {
	Type    string `json:"type"`
	Message *struct {
		ID    string          `json:"id"`
		Model string          `json:"model"`
		Usage *anthropicUsage `json:"usage"`
	} `json:"message"`
	Delta *struct {
		Type       string `json:"type"`
		Text       string `json:"text"`
		StopReason string `json:"stop_reason"`
	} `json:"delta"`
	Usage *anthropicUsage `json:"usage"`
	Error *struct {
		Type string `json:"type"`
	} `json:"error"`
}

// errorType returns the type of an error event, or "".
func (e anthropicEvent) errorType() string {
	if e.Error == nil {
		return ""
	}
	return e.Error.Type
}
