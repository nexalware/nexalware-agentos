package models

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

var weatherTool = ToolDef{
	Name:        "weather",
	Description: "Current weather in a city.",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`),
}

func toolHistory() []Message {
	return []Message{
		{Role: RoleSystem, Parts: []Part{{Text: "Be brief."}}},
		{Role: RoleUser, Parts: []Part{{Text: "Weather in Lagos and Abuja?"}}},
		{Role: RoleAssistant, Parts: []Part{{Text: "Checking."}}, ToolCalls: []ToolCall{
			{ID: "c1", Name: "weather", Arguments: `{"city":"Lagos"}`},
			{ID: "c2", Name: "weather", Arguments: `{"city":"Abuja"}`},
		}},
		{Role: RoleTool, ToolCallID: "c1", Parts: []Part{{Text: `{"temp":31}`}}},
		{Role: RoleTool, ToolCallID: "c2", IsError: true, Parts: []Part{{Text: "service down"}}},
	}
}

func asJSON(t *testing.T, v any) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestOpenAISendsToolsAndToolHistory(t *testing.T) {
	up := newUpstream(t, jsonReply(`{"id":"r1","model":"m","choices":[{"message":{"content":null,"tool_calls":[
		{"id":"c3","type":"function","function":{"name":"weather","arguments":"{\"city\":\"Kano\"}"}}]},
		"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":10,"completion_tokens":5}}`))
	p := NewOpenAI(ProviderConfig{Name: "groq", BaseURL: up.server.URL, APIKey: "sk"}, up.server.Client(), "max_tokens")

	got, err := p.Complete(context.Background(), Request{Model: "m", Messages: toolHistory(), Tools: []ToolDef{weatherTool}})
	if err != nil {
		t.Fatal(err)
	}

	body := up.last()
	wantTools := `[{"function":{"description":"Current weather in a city.","name":"weather","parameters":{"properties":{"city":{"type":"string"}},"required":["city"],"type":"object"}},"type":"function"}]`
	if asJSON(t, body["tools"]) != wantTools {
		t.Fatalf("tools = %s", asJSON(t, body["tools"]))
	}
	messages := body["messages"].([]any)
	assistant := asJSON(t, messages[2])
	if !strings.Contains(assistant, `"tool_calls":[{"function":{"arguments":"{\"city\":\"Lagos\"}","name":"weather"},"id":"c1","type":"function"}`) ||
		!strings.Contains(assistant, `"content":"Checking."`) {
		t.Fatalf("assistant = %s", assistant)
	}
	if asJSON(t, messages[3]) != `{"content":"{\"temp\":31}","role":"tool","tool_call_id":"c1"}` {
		t.Fatalf("tool result = %s", asJSON(t, messages[3]))
	}
	want := []ToolCall{{ID: "c3", Name: "weather", Arguments: `{"city":"Kano"}`}}
	if !reflect.DeepEqual(got.ToolCalls, want) || got.FinishReason != FinishToolCalls {
		t.Fatalf("got %+v", got)
	}
}

func TestOpenAIToolCallsWinOverAStopReasonAndGetIDs(t *testing.T) {
	up := newUpstream(t, jsonReply(`{"choices":[{"message":{"content":"","tool_calls":[
		{"function":{"name":"weather","arguments":""}}]},"finish_reason":"stop"}],
		"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	p := NewOpenAI(ProviderConfig{Name: "ollama", BaseURL: up.server.URL}, up.server.Client(), "max_tokens")

	got, err := p.Complete(context.Background(), Request{Model: "m", Messages: userSays("hi"), Tools: []ToolDef{weatherTool}})
	if err != nil {
		t.Fatal(err)
	}

	want := []ToolCall{{ID: "call_0", Name: "weather", Arguments: "{}"}}
	if !reflect.DeepEqual(got.ToolCalls, want) || got.FinishReason != FinishToolCalls {
		t.Fatalf("got %+v", got)
	}
}

func TestOpenAIStreamAssemblesToolCalls(t *testing.T) {
	up := newUpstream(t, sseReply(
		`{"id":"r","choices":[{"delta":{"content":"Let me check."}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"id":"c1","function":{"name":"weather","arguments":"{\"ci"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":1,"id":"c2","function":{"name":"weather","arguments":"{\"city\":\"Abuja\"}"}}]}}]}`,
		`{"choices":[{"delta":{"tool_calls":[{"index":0,"function":{"arguments":"ty\":\"Lagos\"}"}}]}}]}`,
		`{"choices":[{"delta":{},"finish_reason":"tool_calls"}]}`,
		`{"choices":[],"usage":{"prompt_tokens":3,"completion_tokens":4}}`,
		`[DONE]`,
	))
	p := NewOpenAI(ProviderConfig{Name: "openai", BaseURL: up.server.URL, APIKey: "sk"}, up.server.Client(), "max_tokens")

	text, end, err := collect(t, p, Request{Model: "m", Messages: userSays("hi"), Tools: []ToolDef{weatherTool}})
	if err != nil {
		t.Fatal(err)
	}

	want := []ToolCall{
		{ID: "c1", Name: "weather", Arguments: `{"city":"Lagos"}`},
		{ID: "c2", Name: "weather", Arguments: `{"city":"Abuja"}`},
	}
	if text != "Let me check." || !reflect.DeepEqual(end.ToolCalls, want) || end.FinishReason != FinishToolCalls {
		t.Fatalf("text %q end %+v", text, end)
	}
}

func TestAnthropicSendsToolsAndMergesToolResults(t *testing.T) {
	up := newUpstream(t, jsonReply(`{"id":"msg","content":[{"type":"text","text":"One more."},
		{"type":"tool_use","id":"tu_1","name":"weather","input":{"city":"Kano"}}],
		"stop_reason":"tool_use","usage":{"input_tokens":5,"output_tokens":7}}`))
	p := NewAnthropic(ProviderConfig{Name: "anthropic", BaseURL: up.server.URL, APIKey: "sk-ant"}, up.server.Client())

	got, err := p.Complete(context.Background(), Request{Model: "claude", Messages: toolHistory(), Tools: []ToolDef{weatherTool}})
	if err != nil {
		t.Fatal(err)
	}

	body := up.last()
	wantTools := `[{"description":"Current weather in a city.","input_schema":{"properties":{"city":{"type":"string"}},"required":["city"],"type":"object"},"name":"weather"}]`
	if asJSON(t, body["tools"]) != wantTools {
		t.Fatalf("tools = %s", asJSON(t, body["tools"]))
	}
	turns := body["messages"].([]any)
	if len(turns) != 3 {
		t.Fatalf("turns = %s", asJSON(t, turns))
	}
	wantAssistant := `{"content":[{"text":"Checking.","type":"text"},{"id":"c1","input":{"city":"Lagos"},"name":"weather","type":"tool_use"},{"id":"c2","input":{"city":"Abuja"},"name":"weather","type":"tool_use"}],"role":"assistant"}`
	if asJSON(t, turns[1]) != wantAssistant {
		t.Fatalf("assistant = %s", asJSON(t, turns[1]))
	}
	wantResults := `{"content":[{"content":"{\"temp\":31}","is_error":false,"tool_use_id":"c1","type":"tool_result"},{"content":"service down","is_error":true,"tool_use_id":"c2","type":"tool_result"}],"role":"user"}`
	if asJSON(t, turns[2]) != wantResults {
		t.Fatalf("results = %s", asJSON(t, turns[2]))
	}
	want := []ToolCall{{ID: "tu_1", Name: "weather", Arguments: `{"city":"Kano"}`}}
	if got.Text != "One more." || !reflect.DeepEqual(got.ToolCalls, want) || got.FinishReason != FinishToolCalls {
		t.Fatalf("got %+v", got)
	}
}

func TestAnthropicStreamAssemblesToolCalls(t *testing.T) {
	up := newUpstream(t, sseReply(
		`{"type":"message_start","message":{"id":"msg","model":"claude","usage":{"input_tokens":5}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Checking."}}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"tu_1","name":"weather","input":{}}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"city\":"}}`,
		`{"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"Lagos\"}"}}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"tu_2","name":"clock","input":{}}}`,
		`{"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":9}}`,
		`{"type":"message_stop"}`,
	))
	p := NewAnthropic(ProviderConfig{Name: "anthropic", BaseURL: up.server.URL, APIKey: "sk-ant"}, up.server.Client())

	text, end, err := collect(t, p, Request{Model: "claude", Messages: userSays("hi"), Tools: []ToolDef{weatherTool}})
	if err != nil {
		t.Fatal(err)
	}

	want := []ToolCall{
		{ID: "tu_1", Name: "weather", Arguments: `{"city":"Lagos"}`},
		{ID: "tu_2", Name: "clock", Arguments: "{}"},
	}
	if text != "Checking." || !reflect.DeepEqual(end.ToolCalls, want) || end.FinishReason != FinishToolCalls {
		t.Fatalf("text %q end %+v", text, end)
	}
}

func TestToolCallsAreBounded(t *testing.T) {
	var calls []string
	for i := range maxToolCalls + 1 {
		calls = append(calls, fmt.Sprintf(`{"id":"c%d","function":{"name":"weather","arguments":"{}"}}`, i))
	}
	up := newUpstream(t, jsonReply(`{"choices":[{"message":{"tool_calls":[`+strings.Join(calls, ",")+
		`]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1}}`))
	p := NewOpenAI(ProviderConfig{Name: "openai", BaseURL: up.server.URL, APIKey: "sk"}, up.server.Client(), "max_tokens")

	_, err := p.Complete(context.Background(), Request{Model: "m", Messages: userSays("hi"), Tools: []ToolDef{weatherTool}})

	assertCode(t, err, CodeBadResponse)
	if _, err := checkToolCalls("x", []ToolCall{{Name: "weather", Arguments: strings.Repeat("a", maxArgumentBytes+1)}}); err == nil {
		t.Fatal("oversized arguments were accepted")
	}
	var s streamedCalls
	if err := s.add("x", maxToolCalls, "id", "weather", ""); err == nil {
		t.Fatal("an out-of-range stream index was accepted")
	}
}

func TestAStreamSaysItStartedAndACutOffCallIsMarked(t *testing.T) {
	up := newUpstream(t, sseReply(
		`{"type":"message_start","message":{"id":"msg","model":"claude","usage":{"input_tokens":5}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"tool_use","id":"tu_1","name":"weather","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"city\":\"Lag"}}`,
		`{"type":"message_delta","delta":{"stop_reason":"max_tokens"},"usage":{"output_tokens":8192}}`,
		`{"type":"message_stop"}`,
	))
	p := NewAnthropic(ProviderConfig{Name: "anthropic", BaseURL: up.server.URL, APIKey: "sk-ant"}, up.server.Client())

	var events []Event
	for event, err := range p.Stream(context.Background(), Request{Model: "claude", Messages: userSays("hi"), Tools: []ToolDef{weatherTool}}) {
		if err != nil {
			t.Fatal(err)
		}
		events = append(events, event)
	}

	if len(events) != 2 || events[0].Text != "" || events[0].End != nil {
		t.Fatalf("the stream did not say it started first: %+v", events)
	}
	if end := events[1].End; end == nil || !end.CutOff || len(end.ToolCalls) != 1 {
		t.Fatalf("end = %+v", events[1].End)
	}
}
