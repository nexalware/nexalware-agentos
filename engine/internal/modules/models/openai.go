package models

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"iter"
	"net/http"
	"strings"
)

var openAIFinishReasons = map[string]FinishReason{
	"stop":           FinishStop,
	"length":         FinishLength,
	"content_filter": FinishContentFilter,
}

// OpenAI is the adapter for the Chat Completions format, used by many providers.
type OpenAI struct {
	name           string
	baseURL        string
	endpoint       string
	headers        http.Header
	client         *http.Client
	maxTokensField string
}

// NewOpenAI builds the adapter.
func NewOpenAI(cfg ProviderConfig, client *http.Client, maxTokensField string) *OpenAI {
	headers := http.Header{}
	if cfg.APIKey != "" {
		headers.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	baseURL := strings.TrimRight(cfg.BaseURL, "/")
	return &OpenAI{
		name:           cfg.Name,
		baseURL:        baseURL,
		endpoint:       baseURL + "/chat/completions",
		headers:        headers,
		client:         client,
		maxTokensField: maxTokensField,
	}
}

// Name returns the provider prefix.
func (p *OpenAI) Name() string {
	return p.name
}

// Complete runs one chat completion.
func (p *OpenAI) Complete(ctx context.Context, req Request) (Completion, error) {
	body, err := postJSON(ctx, p.client, p.name, p.endpoint, p.headers, p.payload(req))
	if err != nil {
		return Completion{}, err
	}
	var parsed openAIResponse
	if err := json.Unmarshal(body, &parsed); err != nil || !parsed.valid() {
		return Completion{}, providerError(CodeBadResponse, p.name, "provider returned an invalid response", 0, err)
	}
	choice := parsed.Choices[0]
	return Completion{
		Text:         deref(choice.Message.Content),
		FinishReason: openAIFinish(deref(choice.FinishReason)),
		Usage:        parsed.Usage.normalised(),
		ResponseID:   boundedID(parsed.ID),
		Model:        boundedID(parsed.Model),
	}, nil
}

// Stream runs one chat completion as a stream.
func (p *OpenAI) Stream(ctx context.Context, req Request) iter.Seq2[Event, error] {
	return func(yield func(Event, error) bool) {
		payload := p.payload(req)
		payload["stream"] = true
		payload["stream_options"] = map[string]any{"include_usage": true}
		var finish, responseID, model string
		var usage *openAIUsage
		for data, err := range streamSSE(ctx, p.client, p.name, p.endpoint, p.headers, payload) {
			if err != nil {
				yield(Event{}, err)
				return
			}
			if data == "[DONE]" {
				break
			}
			var chunk openAIChunk
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				yield(Event{}, providerError(CodeBadResponse, p.name, "provider returned an invalid stream", 0, err))
				return
			}
			responseID = firstNonEmpty(responseID, chunk.ID)
			model = firstNonEmpty(model, chunk.Model)
			if chunk.Usage != nil {
				usage = chunk.Usage
			}
			if len(chunk.Choices) == 0 {
				continue
			}
			choice := chunk.Choices[0]
			if text := deref(choice.Delta.Content); text != "" && !yield(Event{Text: text}, nil) {
				return
			}
			finish = firstNonEmpty(deref(choice.FinishReason), finish)
		}
		if finish == "" {
			yield(Event{}, providerError(CodeBadResponse, p.name, "provider stream ended early", 0, nil))
			return
		}
		yield(Event{End: &Completion{
			FinishReason: openAIFinish(finish),
			Usage:        usage.normalised(),
			ResponseID:   boundedID(responseID),
			Model:        boundedID(model),
		}}, nil)
	}
}

// payload builds the upstream request body.
func (p *OpenAI) payload(req Request) map[string]any {
	messages := make([]map[string]any, 0, len(req.Messages))
	for _, m := range req.Messages {
		messages = append(messages, map[string]any{"role": string(m.Role), "content": openAIContent(m)})
	}
	payload := map[string]any{"model": req.Model, "messages": messages}
	if req.MaxTokens != nil {
		payload[p.maxTokensField] = *req.MaxTokens
	}
	if req.Temperature != nil {
		payload["temperature"] = *req.Temperature
	}
	if len(req.Stop) > 0 {
		payload["stop"] = req.Stop
	}
	return payload
}

// openAIContent sends text-only messages as a string, others as text and image parts.
func openAIContent(m Message) any {
	if !m.HasImages() {
		return m.Text()
	}
	parts := make([]map[string]any, 0, len(m.Parts))
	for _, part := range m.Parts {
		if part.Image == nil {
			parts = append(parts, map[string]any{"type": "text", "text": part.Text})
			continue
		}
		url := "data:" + part.Image.MediaType + ";base64," + base64.StdEncoding.EncodeToString(part.Image.Data)
		parts = append(parts, map[string]any{"type": "image_url", "image_url": map[string]any{"url": url}})
	}
	return parts
}

// openAIFinish maps an upstream finish reason; unknown ones become "other".
func openAIFinish(reason string) FinishReason {
	if mapped, ok := openAIFinishReasons[reason]; ok {
		return mapped
	}
	return FinishOther
}

// openAIUsage is the usage object; pointers tell "absent" from zero.
type openAIUsage struct {
	PromptTokens        *int64 `json:"prompt_tokens"`
	CompletionTokens    *int64 `json:"completion_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int64 `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

// normalised converts upstream counts; cached tokens are part of prompt tokens.
func (u *openAIUsage) normalised() Usage {
	if u == nil {
		return Usage{}
	}
	usage := Usage{InputTokens: deref(u.PromptTokens), OutputTokens: deref(u.CompletionTokens)}
	if u.PromptTokensDetails != nil {
		usage.CacheReadTokens = u.PromptTokensDetails.CachedTokens
	}
	return usage
}

// openAIResponse is the subset of a completion response the engine reads.
type openAIResponse struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content *string `json:"content"`
		} `json:"message"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage `json:"usage"`
}

// valid checks the fields a usable reply must have, rejecting negative counts.
func (r openAIResponse) valid() bool {
	u := r.Usage
	return len(r.Choices) > 0 && u != nil && u.PromptTokens != nil && u.CompletionTokens != nil &&
		*u.PromptTokens >= 0 && *u.CompletionTokens >= 0
}

// openAIChunk is one streamed chunk; the last one carries usage and no choices.
type openAIChunk struct {
	ID      string `json:"id"`
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content *string `json:"content"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage `json:"usage"`
}

// deref returns the pointed-to value, or the zero value for nil.
func deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// firstNonEmpty returns the first non-empty string.
func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
