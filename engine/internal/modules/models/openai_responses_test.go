package models

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

const responsesCall = `{"id":"resp_1","model":"gpt","status":"completed","output":[
	{"type":"reasoning","id":"rs_1","encrypted_content":"secret","summary":[]},
	{"type":"function_call","id":"fc_1","call_id":"c1","name":"weather","arguments":"{\"city\":\"Kano\"}"}],
	"usage":{"input_tokens":10,"output_tokens":5,"input_tokens_details":{"cached_tokens":4,"cache_write_tokens":3}}}`

func responsesAdapter(t *testing.T, up *upstream) *OpenAIResponses {
	t.Helper()
	return NewOpenAIResponses(ProviderConfig{Name: "openai", BaseURL: up.server.URL, APIKey: "sk", MaxTokensField: "max_completion_tokens"}, up.server.Client())
}

func TestResponsesSendsToolsAndReturnsTheThinkingWithTheirResults(t *testing.T) {
	up := newUpstream(t, jsonReply(responsesCall))
	p := responsesAdapter(t, up)
	few := 5
	req := Request{Model: "gpt", Messages: userSays("Weather in Kano?"), Tools: []ToolDef{weatherTool}, Thinking: ThinkHigh, MaxTokens: &few}
	got, err := p.Complete(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if got.FinishReason != FinishToolCalls || got.ToolCalls[0] != (ToolCall{ID: "c1", Name: "weather", Arguments: `{"city":"Kano"}`}) {
		t.Fatalf("completion = %+v", got)
	}
	if got.Usage != (Usage{InputTokens: 10, OutputTokens: 5, CacheReadTokens: 4, CacheWriteTokens: 3}) {
		t.Fatalf("usage = %+v", got.Usage)
	}
	body := up.last()
	if body["store"] != false || body["max_output_tokens"] != 16.0 || asJSON(t, body["reasoning"]) != `{"effort":"high"}` {
		t.Fatalf("body = %s", asJSON(t, body))
	}
	if sent := body["tools"].([]any)[0].(map[string]any); sent["name"] != "weather" || sent["strict"] != false {
		t.Fatalf("tool = %v", sent)
	}

	req.Messages = append(req.Messages, Message{Role: RoleAssistant, ToolCalls: got.ToolCalls},
		Message{Role: RoleTool, ToolCallID: "c1", Parts: []Part{{Text: "31"}}})
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, item := range up.last()["input"].([]any) {
		kind, _ := item.(map[string]any)["type"].(string)
		kinds = append(kinds, kind)
	}
	if strings.Join(kinds, ",") != ",reasoning,function_call,function_call_output" {
		t.Fatalf("items = %v", kinds)
	}

	req.Model = "another"
	if _, err := p.Complete(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(asJSON(t, up.last()), "secret") {
		t.Fatal("one model's thinking was sent to another")
	}
}

func TestResponsesStreams(t *testing.T) {
	end := strings.ReplaceAll(strings.ReplaceAll(responsesCall, "\n", ""), "\t", "")
	up := newUpstream(t, sseReply(`{"type":"response.created"}`, `{"type":"response.output_text.delta","delta":"Let me "}`,
		`{"type":"response.output_text.delta","delta":"check."}`, `{"type":"response.completed","response":`+end+`}`))
	text, done, err := collect(t, responsesAdapter(t, up), Request{Model: "gpt", Messages: userSays("hi")})
	if err != nil || text != "Let me check." || len(done.ToolCalls) != 1 || done.FinishReason != FinishToolCalls {
		t.Fatalf("text %q end %+v err %v", text, done, err)
	}
}

func TestResponsesFailures(t *testing.T) {
	cases := map[string]struct {
		lines []string
		want  Code
	}{
		"failed reply": {[]string{`{"type":"response.failed","response":{"status":"failed","error":{"code":"server_error","message":"boom"}}}`}, CodeUnavailable},
		"rate limit":   {[]string{`{"type":"error","code":"rate_limit_exceeded","message":"slow down"}`}, CodeRateLimited},
		"ended early":  {[]string{`{"type":"response.created"}`}, CodeBadResponse},
		"not JSON":     {[]string{`nope`}, CodeBadResponse},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, _, err := collect(t, responsesAdapter(t, newUpstream(t, sseReply(c.lines...))), Request{Model: "gpt", Messages: userSays("hi")})
			e, ok := AsError(err)
			if !ok || e.Code != c.want || strings.Contains(e.Message, "boom") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestResponsesSaysWhenAReplyWasCutOff(t *testing.T) {
	up := newUpstream(t, jsonReply(`{"status":"incomplete","incomplete_details":{"reason":"max_output_tokens"},
		"output":[{"type":"message","content":[{"type":"output_text","text":"Half"}]}],"usage":{"input_tokens":1,"output_tokens":1}}`))
	got, err := responsesAdapter(t, up).Complete(context.Background(), Request{Model: "gpt", Messages: userSays("hi")})
	if err != nil || got.Text != "Half" || got.FinishReason != FinishLength {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestOnlyOpenAIsOwnAddressUsesResponses(t *testing.T) {
	for address, want := range map[string]bool{
		"https://api.openai.com/v1": true, "https://eu.api.openai.com/v1": true,
		"https://proxy.example.com/v1": false, "https://api.openai.com.evil.test/v1": false,
	} {
		_, got := buildProvider(ProviderConfig{Name: "openai", Kind: "openai", BaseURL: address}, nil).(*OpenAIResponses)
		if got != want {
			t.Errorf("%s: %v, want %v", address, got, want)
		}
	}
}

func TestOldThinkingIsForgotten(t *testing.T) {
	var kept thoughts
	for i := range keptThoughts + 1 {
		id, _ := json.Marshal(i)
		kept.keep("m", string(id), []thought{{ID: "t"}})
	}
	if len(kept.kept) != keptThoughts || kept.of("m", "0") != nil {
		t.Fatalf("kept %d", len(kept.kept))
	}
}
