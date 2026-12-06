//go:build live

package engine_test

import (
	"context"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nexalware/nexalware-agentos/engine"
	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
)

// TestLiveAgentRuns runs a real agent with a tool on each configured provider, several at once.
func TestLiveAgentRuns(t *testing.T) {
	environment := map[string]string{}
	for _, key := range []string{"GROQ_API_KEY", "ANTHROPIC_API_KEY", "OPENAI_API_KEY"} {
		if v := os.Getenv(key); v != "" {
			environment[key] = v
		}
	}
	if len(environment) == 0 {
		t.Skip("no provider keys in the environment")
	}
	dir := t.TempDir()
	e, err := engine.New(engine.Options{
		Config: dir + "/nexalware.toml", EnvFile: dir + "/.env", InProcess: true, Environment: environment,
	})
	if err != nil {
		t.Fatal(err)
	}
	run(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	if err := e.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	var chosen []string
	if environment["GROQ_API_KEY"] != "" {
		chosen = append(chosen, "groq/qwen/qwen3.8-27b", "groq/openai/gpt-oss-120b")
	}
	if environment["ANTHROPIC_API_KEY"] != "" {
		chosen = append(chosen, "anthropic/claude-haiku-5-5", "anthropic/claude-sonnet-5-5")
	}
	chosen = append(chosen, "nexalware/standard", "nexalware/agent")
	var wg sync.WaitGroup
	for _, model := range chosen {
		wg.Add(1)
		go func() {
			defer wg.Done()
			liveAgent(t, ctx, e.Client(), model)
		}()
	}
	wg.Wait()
}

func liveAgent(t *testing.T, ctx context.Context, client agentosv1.EngineClient, model string) {
	stream, err := client.RunAgent(ctx)
	if err != nil {
		t.Error(err)
		return
	}
	budget := 0.05
	err = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Start{Start: &agentosv1.StartRun{
		Agent: &agentosv1.AgentSpec{
			Name: "weather", Model: model, Instructions: "You answer weather questions. Always use the weather tool.",
			Limits: &agentosv1.AgentLimits{MaxCostUsd: &budget},
			Tools: []*agentosv1.ToolSpec{{
				Name: "weather", Description: "Current weather in a city.",
				ParametersJson: `{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}`,
				Kind:           &agentosv1.ToolSpec_Function{Function: &agentosv1.FunctionTool{}},
			}},
		},
		Input: &agentosv1.Message{Role: agentosv1.Role_ROLE_USER, Content: []*agentosv1.ContentPart{
			{Part: &agentosv1.ContentPart_Text{Text: "What's the weather in Lagos and in Abuja?"}}}},
	}}})
	if err != nil {
		t.Error(err)
		return
	}
	var calls []string
	var text strings.Builder
	for {
		event, err := stream.Recv()
		if err != nil {
			t.Errorf("%s: %v", model, err)
			return
		}
		switch e := event.GetEvent().(type) {
		case *agentosv1.AgentEvent_Text:
			text.WriteString(e.Text.GetText())
		case *agentosv1.AgentEvent_ToolCall:
			calls = append(calls, e.ToolCall.GetArgumentsJson())
			result := `{"temp_c":31,"sky":"sunny"}`
			if strings.Contains(e.ToolCall.GetArgumentsJson(), "Abuja") {
				result = `{"temp_c":27,"sky":"rain"}`
			}
			_ = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_ToolResult{
				ToolResult: &agentosv1.ToolResult{CallId: e.ToolCall.GetCallId(), Result: &agentosv1.ToolResult_OutputJson{OutputJson: result}}}})
		case *agentosv1.AgentEvent_Completed:
			c := e.Completed
			if len(calls) < 2 || !strings.Contains(c.GetText(), "31") || !strings.Contains(c.GetText(), "27") {
				t.Errorf("%s: calls %v, answer %q", model, calls, c.GetText())
			}
			t.Logf("%s: %d steps, %d tool calls, $%.5f (known %v): %.100q", model, c.GetSteps(), c.GetToolCalls(),
				c.GetCostUsd(), c.GetCostKnown(), c.GetText())
			return
		}
	}
}

// TestLiveAgentRemembers checks that a real model uses a thread's recalled history.
func TestLiveAgentRemembers(t *testing.T) {
	key := os.Getenv("GROQ_API_KEY")
	if key == "" {
		t.Skip("GROQ_API_KEY is not set")
	}
	dir := t.TempDir()
	if err := os.WriteFile(dir+"/nexalware.toml", []byte("[memory]\npath = \""+dir+"/agentos.db\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e, err := engine.New(engine.Options{
		Config: dir + "/nexalware.toml", EnvFile: dir + "/.env", InProcess: true,
		Environment: map[string]string{"GROQ_API_KEY": key},
	})
	if err != nil {
		t.Fatal(err)
	}
	run(t, e)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := e.WaitReady(ctx); err != nil {
		t.Fatal(err)
	}
	ask := func(question string) string {
		stream, err := e.Client().RunAgent(ctx)
		if err != nil {
			t.Fatal(err)
		}
		err = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Start{Start: &agentosv1.StartRun{
			Agent:  &agentosv1.AgentSpec{Name: "memo", Model: "groq/qwen/qwen3.8-27b", Memory: true, Instructions: "Answer in a few words."},
			Input:  &agentosv1.Message{Role: agentosv1.Role_ROLE_USER, Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: question}}}},
			Labels: &agentosv1.CallLabels{Thread: "live-memory"},
		}}})
		if err != nil {
			t.Fatal(err)
		}
		for {
			event, err := stream.Recv()
			if err != nil {
				t.Fatalf("%s: %v", question, err)
			}
			if done := event.GetCompleted(); done != nil {
				_ = stream.CloseSend()
				return done.GetText()
			}
		}
	}
	ask("My favourite colour is teal. Reply only: OK.")
	answer := ask("What is my favourite colour?")
	t.Logf("recalled: %q", answer)
	if !strings.Contains(strings.ToLower(answer), "teal") {
		t.Fatalf("the agent did not recall the thread: %q", answer)
	}
}
