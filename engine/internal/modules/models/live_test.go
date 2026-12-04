//go:build live

package models

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

// TestLiveToolCalling runs real tool exchanges on every catalog chat model whose provider is configured.
func TestLiveToolCalling(t *testing.T) {
	resolved, err := (&Settings{}).Resolve(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := BuiltinCatalog()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 90 * time.Second}
	var seen []string
	for _, m := range catalog.Chat {
		if slices.Contains(seen, m.Model) {
			continue
		}
		seen = append(seen, m.Model)
		prefix, native, _ := strings.Cut(m.Model, "/")
		i := slices.IndexFunc(resolved.Providers, func(p ProviderConfig) bool { return p.Name == prefix })
		if i < 0 {
			continue
		}
		p := buildProvider(resolved.Providers[i], client)
		t.Run(m.Model, func(t *testing.T) {
			if _, err := p.Complete(context.Background(), liveRequest(native, liveStart("Hi"))); isUnreachable(err) {
				t.Skip("provider is unreachable")
			}
			t.Run("one call then answer", func(t *testing.T) { liveOneCall(t, p, native) })
			t.Run("two cities and a failing tool", func(t *testing.T) { liveTwoCities(t, p, native) })
			t.Run("streamed call", func(t *testing.T) { liveStreamedCall(t, p, native) })
		})
	}
}

// isUnreachable reports whether a provider could not be reached at all, e.g. Ollama not running.
func isUnreachable(err error) bool {
	e, ok := AsError(err)
	return ok && e.Code == CodeUnavailable && strings.Contains(e.Error(), "unreachable")
}

func liveRequest(native string, messages []Message) Request {
	maxTokens := 2048
	return Request{Model: native, Messages: messages, Tools: []ToolDef{weatherTool}, MaxTokens: &maxTokens}
}

func liveStart(question string) []Message {
	return []Message{
		{Role: RoleSystem, Parts: []Part{{Text: "You answer weather questions. Always use the weather tool; never guess."}}},
		{Role: RoleUser, Parts: []Part{{Text: question}}},
	}
}

func liveCity(t *testing.T, c ToolCall) string {
	t.Helper()
	var args struct {
		City string `json:"city"`
	}
	if c.Name != "weather" || json.Unmarshal([]byte(c.Arguments), &args) != nil || args.City == "" {
		t.Fatalf("bad tool call %+v", c)
	}
	return args.City
}

func liveOneCall(t *testing.T, p Provider, native string) {
	ctx := context.Background()
	messages := liveStart("What is the weather in Lagos right now?")
	got, err := p.Complete(ctx, liveRequest(native, messages))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.ToolCalls) == 0 || got.FinishReason != FinishToolCalls {
		t.Fatalf("no tool call: %+v", got)
	}
	if city := liveCity(t, got.ToolCalls[0]); !strings.Contains(city, "Lagos") {
		t.Fatalf("city = %q", city)
	}
	messages = append(messages, Message{Role: RoleAssistant, Parts: []Part{{Text: got.Text}}, ToolCalls: got.ToolCalls[:1]},
		Message{Role: RoleTool, ToolCallID: got.ToolCalls[0].ID, Parts: []Part{{Text: `{"temp_c":31,"sky":"sunny"}`}}})
	final, err := p.Complete(ctx, liveRequest(native, messages))
	if err != nil {
		t.Fatal(err)
	}
	if len(final.ToolCalls) != 0 || !strings.Contains(final.Text, "31") {
		t.Fatalf("final = %+v", final)
	}
}

func liveTwoCities(t *testing.T, p Provider, native string) {
	ctx := context.Background()
	messages := liveStart("What is the weather in Lagos and in Abuja?")
	asked := map[string]bool{}
	for range 4 {
		got, err := p.Complete(ctx, liveRequest(native, messages))
		if err != nil {
			t.Fatal(err)
		}
		if len(got.ToolCalls) == 0 {
			if !asked["Lagos"] || !asked["Abuja"] || got.Text == "" {
				t.Fatalf("answered without both cities: asked %v, text %q", asked, got.Text)
			}
			t.Logf("answer: %.120q", got.Text)
			return
		}
		messages = append(messages, Message{Role: RoleAssistant, Parts: []Part{{Text: got.Text}}, ToolCalls: got.ToolCalls})
		for _, c := range got.ToolCalls {
			city := liveCity(t, c)
			for _, name := range []string{"Lagos", "Abuja"} {
				asked[name] = asked[name] || strings.Contains(city, name)
			}
			result := Message{Role: RoleTool, ToolCallID: c.ID, Parts: []Part{{Text: `{"temp_c":31}`}}}
			if strings.Contains(city, "Abuja") {
				result = Message{Role: RoleTool, ToolCallID: c.ID, IsError: true, Parts: []Part{{Text: "weather service is down"}}}
			}
			messages = append(messages, result)
		}
		t.Logf("step: %d tool calls", len(got.ToolCalls))
	}
	t.Fatal("no answer after 4 steps")
}

func liveStreamedCall(t *testing.T, p Provider, native string) {
	_, end, err := collect(t, p, liveRequest(native, liveStart("What is the weather in Kano?")))
	if err != nil {
		t.Fatal(err)
	}
	if end == nil || len(end.ToolCalls) == 0 || !strings.Contains(liveCity(t, end.ToolCalls[0]), "Kano") {
		t.Fatalf("end = %+v", end)
	}
}

// TestLiveCommands gives every catalog chat model with tools the commands practice task of models
// check; the catalog marks "commands" only on models that pass it.
func TestLiveCommands(t *testing.T) {
	resolved, err := (&Settings{}).Resolve(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := BuiltinCatalog()
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Timeout: 90 * time.Second}
	seen := map[string]bool{}
	for _, m := range catalog.Chat {
		prefix, _, _ := strings.Cut(m.Model, "/")
		i := slices.IndexFunc(resolved.Providers, func(p ProviderConfig) bool { return p.Name == prefix })
		if seen[m.Model] || i < 0 || !m.Has(FeatureTools) {
			continue
		}
		seen[m.Model] = true
		t.Run(m.Model, func(t *testing.T) {
			passed := 0
			for try := range 3 {
				err := ProbeCommands(context.Background(), resolved.Providers[i], client, m.Model)
				if isUnreachable(err) {
					t.Skip("provider is unreachable")
				}
				if err == nil {
					passed++
				} else {
					t.Logf("try %d: %v", try+1, err)
				}
			}
			t.Logf("passed %d of 3; catalog says commands = %v", passed, m.Has(FeatureCommands))
			if (passed == 3) != m.Has(FeatureCommands) {
				t.Errorf("passed %d of 3 tries, but the catalog says commands = %v", passed, m.Has(FeatureCommands))
			}
		})
	}
}
