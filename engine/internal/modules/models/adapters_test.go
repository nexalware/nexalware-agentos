package models

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type upstream struct {
	t        *testing.T
	server   *httptest.Server
	bodies   []map[string]any
	headers  []http.Header
	response func(w http.ResponseWriter, r *http.Request)
}

func newUpstream(t *testing.T, response func(w http.ResponseWriter, r *http.Request)) *upstream {
	t.Helper()
	u := &upstream{t: t, response: response}
	u.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		u.bodies = append(u.bodies, body)
		u.headers = append(u.headers, r.Header.Clone())
		u.response(w, r)
	}))
	t.Cleanup(u.server.Close)
	return u
}

func (u *upstream) last() map[string]any {
	u.t.Helper()
	if len(u.bodies) == 0 {
		u.t.Fatal("no upstream request")
	}
	return u.bodies[len(u.bodies)-1]
}

func jsonReply(body string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, body)
	}
}

func sseReply(lines ...string) func(http.ResponseWriter, *http.Request) {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, line := range lines {
			fmt.Fprintf(w, "data: %s\n\n", line)
		}
	}
}

func userSays(text string) []Message {
	return []Message{{Role: RoleUser, Parts: []Part{{Text: text}}}}
}

func collect(t *testing.T, p Provider, req Request) (string, *Completion, error) {
	t.Helper()
	var text strings.Builder
	for event, err := range p.Stream(context.Background(), req) {
		if err != nil {
			return text.String(), nil, err
		}
		if event.End != nil {
			return text.String(), event.End, nil
		}
		text.WriteString(event.Text)
	}
	return text.String(), nil, nil
}

const openAIReply = `{"id":"chatcmpl-1","model":"m-1","choices":[{"message":{"content":"Hello."},"finish_reason":"stop"}],
"usage":{"prompt_tokens":2048,"completion_tokens":3,"prompt_tokens_details":{"cached_tokens":1536}}}`

func TestOpenAISendsCompatiblePayloadAndParsesUsage(t *testing.T) {
	up := newUpstream(t, jsonReply(openAIReply))
	p := NewOpenAI(ProviderConfig{Name: "groq", BaseURL: up.server.URL, APIKey: "sk"}, up.server.Client(), "max_completion_tokens")
	maxTokens := 50
	img, err := NewImage("image/png", pngHeader(64, 64))
	if err != nil {
		t.Fatal(err)
	}
	messages := []Message{{Role: RoleUser, Parts: []Part{{Text: "What is this?"}, {Image: img}}}}

	got, err := p.Complete(context.Background(), Request{Model: "m", Messages: messages, MaxTokens: &maxTokens, Stop: []string{"END"}})
	if err != nil {
		t.Fatal(err)
	}

	body := up.last()
	if body["max_completion_tokens"] != float64(50) || body["temperature"] != nil {
		t.Errorf("payload = %v", body)
	}
	if fmt.Sprint(body["stop"]) != "[END]" {
		t.Errorf("stop = %v", body["stop"])
	}
	parts := body["messages"].([]any)[0].(map[string]any)["content"].([]any)
	url := parts[1].(map[string]any)["image_url"].(map[string]any)["url"].(string)
	if !strings.HasPrefix(url, "data:image/png;base64,") {
		t.Errorf("image url = %.40s", url)
	}
	if up.headers[0].Get("Authorization") != "Bearer sk" {
		t.Error("missing bearer token")
	}
	want := Usage{InputTokens: 2048, OutputTokens: 3, CacheReadTokens: 1536}
	if got.Text != "Hello." || got.Usage != want || got.ResponseID != "chatcmpl-1" || got.FinishReason != FinishStop {
		t.Errorf("completion = %+v", got)
	}
}

func TestOllamaUsesMaxTokensAndNoAuthorization(t *testing.T) {
	up := newUpstream(t, jsonReply(openAIReply))
	p := NewOpenAI(ProviderConfig{Name: "ollama", BaseURL: up.server.URL}, up.server.Client(), "max_tokens")
	maxTokens := 9

	if _, err := p.Complete(context.Background(), Request{Model: "gemma3:4b", Messages: userSays("hi"), MaxTokens: &maxTokens}); err != nil {
		t.Fatal(err)
	}
	if up.last()["max_tokens"] != float64(9) || up.headers[0].Get("Authorization") != "" {
		t.Errorf("payload = %v, auth = %q", up.last(), up.headers[0].Get("Authorization"))
	}
}

func TestOpenAIStreamSkipsEmptyAndReasoningChunks(t *testing.T) {
	up := newUpstream(t, sseReply(
		`{"id":"c1","model":"m-1","choices":[{"delta":{"content":""}}]}`,
		`{"choices":[{"delta":{"reasoning":"thinking..."}}]}`,
		`{"choices":[{"delta":{"content":"Hel"}}]}`,
		`{"choices":[{"delta":{"content":"lo"}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"stop"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":9,"completion_tokens":4}}`,
		`[DONE]`))
	p := NewOpenAI(ProviderConfig{Name: "groq", BaseURL: up.server.URL, APIKey: "k"}, up.server.Client(), "max_completion_tokens")

	text, end, err := collect(t, p, Request{Model: "m", Messages: userSays("hi")})

	if err != nil || text != "Hello" || end == nil || end.Usage.OutputTokens != 4 || end.ResponseID != "c1" {
		t.Fatalf("text=%q end=%+v err=%v", text, end, err)
	}
	if up.last()["stream"] != true || up.last()["stream_options"] == nil {
		t.Errorf("payload = %v", up.last())
	}
}

func TestOpenAIStreamWithoutFinishIsBadResponse(t *testing.T) {
	up := newUpstream(t, sseReply(`{"choices":[{"delta":{"content":"cut"}}]}`))
	p := NewOpenAI(ProviderConfig{Name: "groq", BaseURL: up.server.URL}, up.server.Client(), "max_completion_tokens")

	_, _, err := collect(t, p, Request{Model: "m", Messages: userSays("hi")})

	assertCode(t, err, CodeBadResponse)
}

func TestAnthropicPayloadMovesSystemAndJoinsTurns(t *testing.T) {
	up := newUpstream(t, jsonReply(`{"id":"msg_1","content":[{"type":"thinking"},{"type":"text","text":"Hi"}],
		"stop_reason":"end_turn","usage":{"input_tokens":5,"output_tokens":7,"cache_read_input_tokens":100}}`))
	p := NewAnthropic(ProviderConfig{Name: "anthropic", BaseURL: up.server.URL, APIKey: "sk-ant"}, up.server.Client())
	messages := []Message{
		{Role: RoleSystem, Parts: []Part{{Text: "Be brief."}}},
		{Role: RoleUser, Parts: []Part{{Text: "Hi"}}},
		{Role: RoleUser, Parts: []Part{{Text: "Are you there?"}}},
	}

	got, err := p.Complete(context.Background(), Request{Model: "claude", Messages: messages, Stop: []string{"END"}})
	if err != nil {
		t.Fatal(err)
	}

	body := up.last()
	system := body["system"].([]any)[0].(map[string]any)
	if system["text"] != "Be brief." || system["cache_control"] == nil || body["cache_control"] == nil {
		t.Errorf("system = %v", body["system"])
	}
	turns := body["messages"].([]any)
	if len(turns) != 1 || turns[0].(map[string]any)["content"] != "Hi\n\nAre you there?" {
		t.Errorf("turns = %v", turns)
	}
	if body["max_tokens"] != float64(8192) || fmt.Sprint(body["stop_sequences"]) != "[END]" || body["temperature"] != nil {
		t.Errorf("payload = %v", body)
	}
	if up.headers[0].Get("x-api-key") != "sk-ant" || up.headers[0].Get("anthropic-version") != AnthropicVersion {
		t.Error("missing Anthropic headers")
	}
	want := Usage{InputTokens: 105, OutputTokens: 7, CacheReadTokens: 100}
	if got.Text != "Hi" || got.Usage != want {
		t.Errorf("completion = %+v", got)
	}
}

func TestAnthropicRefusesConversationsItCannotTake(t *testing.T) {
	up := newUpstream(t, jsonReply(`{}`))
	p := NewAnthropic(ProviderConfig{Name: "anthropic", BaseURL: up.server.URL, APIKey: "k"}, up.server.Client())
	prefill := []Message{
		{Role: RoleUser, Parts: []Part{{Text: "Hi"}}},
		{Role: RoleAssistant, Parts: []Part{{Text: "Prefill"}}},
	}

	_, err := p.Complete(context.Background(), Request{Model: "claude", Messages: prefill})

	assertCode(t, err, CodeRejected)
	if len(up.bodies) != 0 {
		t.Error("a doomed request was sent")
	}
}

func TestAnthropicStreamSkipsThinkingAndMapsErrors(t *testing.T) {
	ok := newUpstream(t, sseReply(
		`{"type":"message_start","message":{"id":"msg_1","model":"claude-x","usage":{"input_tokens":5,"cache_read_input_tokens":100}}}`,
		`{"type":"ping"}`,
		`{"type":"content_block_delta","delta":{"type":"thinking_delta","thinking":"hm"}}`,
		`{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hi "}}`,
		`{"type":"content_block_delta","delta":{"type":"text_delta","text":"there"}}`,
		`{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":7}}`,
		`{"type":"message_stop"}`))
	p := NewAnthropic(ProviderConfig{Name: "anthropic", BaseURL: ok.server.URL, APIKey: "k"}, ok.server.Client())

	text, end, err := collect(t, p, Request{Model: "claude", Messages: userSays("hi")})

	if err != nil || text != "Hi there" || end.Usage.InputTokens != 105 || end.Usage.OutputTokens != 7 {
		t.Fatalf("text=%q end=%+v err=%v", text, end, err)
	}

	overloaded := newUpstream(t, sseReply(`{"type":"error","error":{"type":"overloaded_error"}}`))
	p = NewAnthropic(ProviderConfig{Name: "anthropic", BaseURL: overloaded.server.URL, APIKey: "k"}, overloaded.server.Client())
	_, _, err = collect(t, p, Request{Model: "claude", Messages: userSays("hi")})
	assertCode(t, err, CodeUnavailable)
}

func TestStatusMapping(t *testing.T) {
	cases := map[int]Code{
		429: CodeRateLimited, 401: CodeAuthFailed, 402: CodeAuthFailed, 403: CodeAuthFailed,
		404: CodeUpstreamNotFound, 408: CodeTimeout, 413: CodeRejected, 500: CodeUnavailable, 529: CodeUnavailable, 400: CodeRejected,
	}
	for status, code := range cases {
		err := statusError("p", status, 0)
		if err.Code != code {
			t.Errorf("status %d -> %s, want %s", status, err.Code, code)
		}
	}
	if statusError("p", 400, 0).Retryable || !statusError("p", 404, 0).Retryable || statusError("p", 404, 0).TripsCircuit {
		t.Error("retry rules are wrong")
	}
	if tooLarge := statusError("p", 413, 0); !tooLarge.Retryable || tooLarge.TripsCircuit {
		t.Error("a request too large for one provider must move on to the next without pausing it")
	}
}

func TestProviderReasonIsShortAndReadable(t *testing.T) {
	long := strings.Repeat("x", 1000)
	cases := map[string]string{
		`{"error":{"message":"Request too large","type":"tokens"}}`: "Request too large",
		`{"error":"model is loading"}`:                              "model is loading",
		`{"message":"bad input"}`:                                   "bad input",
		"Service\n  overloaded\n":                                   "Service overloaded",
		"":                                                          "",
	}
	for body, want := range cases {
		if got := providerReason([]byte(body)); got != want {
			t.Errorf("providerReason(%q) = %q, want %q", body, got, want)
		}
	}
	if got := providerReason([]byte(long)); len([]rune(got)) != maxReasonRunes+1 {
		t.Errorf("long reason was not cut: %d runes", len([]rune(got)))
	}
}

func TestRefusedRequestKeepsTheProviderReason(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusRequestEntityTooLarge)
		_, _ = w.Write([]byte(`{"error":{"message":"Request too large for model on tokens per minute"}}`))
	}))
	defer server.Close()

	_, err := sendRaw(t.Context(), server.Client(), "groq", http.MethodPost, server.URL, http.Header{}, "application/json", []byte("{}"))

	e, ok := AsError(err)
	if !ok || !e.Retryable || e.Detail != "Request too large for model on tokens per minute" {
		t.Fatalf("err = %+v", err)
	}
	if strings.Contains(e.Error(), "tokens per minute") {
		t.Error("the provider's own words leaked into the caller-facing message")
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 2, 12, 0, 0, 0, time.UTC)
	cases := map[string]time.Duration{
		"2": 2 * time.Second, "1.5": 1500 * time.Millisecond, "0": 0, "-3": 0, "soon": 0, "NaN": 0,
		"99999": maxRetryAfter, "1e300": maxRetryAfter, "": 0,
		now.Add(20 * time.Second).Format(http.TimeFormat):  20 * time.Second,
		now.Add(-20 * time.Second).Format(http.TimeFormat): 0,
	}
	for value, want := range cases {
		if got := parseRetryAfter(value, now); got != want {
			t.Errorf("parseRetryAfter(%q) = %v, want %v", value, got, want)
		}
	}
}

func assertCode(t *testing.T, err error, code Code) {
	t.Helper()
	e, ok := AsError(err)
	if !ok || e.Code != code {
		t.Fatalf("error = %v, want code %s", err, code)
	}
}

func pngHeader(width, height uint32) []byte {
	b := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR")
	b = append(b, byte(width>>24), byte(width>>16), byte(width>>8), byte(width))
	b = append(b, byte(height>>24), byte(height>>16), byte(height>>8), byte(height))
	return append(b, 8, 2, 0, 0, 0)
}
