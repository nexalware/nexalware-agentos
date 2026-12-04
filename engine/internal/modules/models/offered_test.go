package models

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeChat answers like an OpenAI-compatible server: a weather call first, then an answer from its
// result; lazy answers without calling the tool.
func fakeChat(lazy bool) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		last := body.Messages[len(body.Messages)-1].Role
		message := map[string]any{"role": "assistant", "content": "It is probably warm."}
		switch {
		case last == "tool":
			message["content"] = "It is 31C in Lagos."
		case !lazy:
			message["content"] = ""
			message["tool_calls"] = []map[string]any{{"id": "c1", "type": "function",
				"function": map[string]string{"name": "weather", "arguments": `{"city":"Lagos"}`}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "x", "model": "m",
			"choices": []map[string]any{{"message": message, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 5, "completion_tokens": 5},
		})
	}
}

func TestListOfferedReadsEachKindOfProvider(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-api-key") == "anthropic-key" {
			_, _ = w.Write([]byte(`{"data":[{"id":"claude-new","max_input_tokens":200000}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"openai/gpt-oss-20b","context_window":131072,"active":true},
			{"id":"whisper-large-v3"},{"id":"llama-guard-4"},{"id":"retired","active":false}]}`))
	})
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"models":[{"name":"qwen3:8b","details":{"parameter_size":"8.2B"}},
			{"name":"gemma3:latest","details":{"parameter_size":"4.3B"}},{"name":"nomic-embed-text:latest"}]}`))
	})
	mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Model string }
		_ = json.NewDecoder(r.Body).Decode(&in)
		if strings.HasPrefix(in.Model, "qwen3") {
			_, _ = w.Write([]byte(`{"capabilities":["completion","tools"],"model_info":{"qwen3.context_length":40960}}`))
			return
		}
		_, _ = w.Write([]byte(`{"capabilities":["completion","vision"],"model_info":{"gemma3.context_length":131072}}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	ctx := t.Context()

	groq, err := ListOffered(ctx, ProviderConfig{Name: "groq", Kind: "groq", BaseURL: server.URL + "/v1", APIKey: "k"}, server.Client())
	if err != nil || len(groq) != 1 || groq[0].Model != "groq/openai/gpt-oss-20b" || groq[0].ContextWindow != 131072 || groq[0].Tools != nil {
		t.Fatalf("groq = %+v, %v", groq, err)
	}
	anthropic, err := ListOffered(ctx, ProviderConfig{Name: "anthropic", Kind: "anthropic", BaseURL: server.URL + "/v1", APIKey: "anthropic-key"}, server.Client())
	if err != nil || len(anthropic) != 1 || anthropic[0].Model != "anthropic/claude-new" || !anthropic[0].Images {
		t.Fatalf("anthropic = %+v, %v", anthropic, err)
	}
	local, err := ListOffered(ctx, ProviderConfig{Name: "ollama", Kind: "ollama", BaseURL: server.URL + "/v1"}, server.Client())
	if err != nil || len(local) != 2 {
		t.Fatalf("ollama = %+v, %v", local, err)
	}
	gemma, qwen := local[0], local[1]
	if gemma.Model != "ollama/gemma3" || *gemma.Tools || !gemma.Images || !gemma.Local {
		t.Errorf("gemma = %+v", gemma)
	}
	if qwen.Model != "ollama/qwen3:8b" || !*qwen.Tools || qwen.ContextWindow != 40960 || qwen.Size != "8.2B" {
		t.Errorf("qwen = %+v", qwen)
	}
}

func TestTheOwnersModelsJoinTheCatalog(t *testing.T) {
	base, err := LoadCatalog([]byte(`
[[chat]]
model = "groq/a"
tier = "standard"
context_window = 1000
[[chat]]
model = "groq/b"
tier = "standard"
context_window = 1000
[[chat]]
model = "groq/b"
tier = "small"
context_window = 1000
`))
	if err != nil {
		t.Fatal(err)
	}
	owner := []ChatModel{
		{Model: "ollama/qwen3:8b", Tier: TierSmall, ContextWindow: 40960, Features: []string{FeatureTools}, Price: &Price{}},
		{Model: "groq/a", Tier: TierFrontier, ContextWindow: 2000},
	}
	merged, err := base.WithOwner(owner, []Unavailable{{Model: "groq/b", Reason: "gone"}})
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range merged.Chat {
		names = append(names, m.Model+"@"+string(m.Tier))
	}
	if got := strings.Join(names, " "); got != "ollama/qwen3:8b@small groq/a@frontier" {
		t.Errorf("merged = %s", got)
	}
	if m, _ := merged.Lookup("ollama/qwen3:8b"); m.Inputs[0] != "text" || m.MinImageSide != 1 {
		t.Errorf("defaults not applied: %+v", m)
	}
	if _, err := base.WithOwner([]ChatModel{{Model: "x", Tier: TierSmall, ContextWindow: 1}}, nil); err == nil || !strings.Contains(err.Error(), "models.chat") {
		t.Errorf("a bad entry was accepted: %v", err)
	}
	if _, err := base.WithOwner(nil, []Unavailable{{Model: "nope"}}); err == nil {
		t.Error("a bad unavailable name was accepted")
	}
}

// scriptedChat answers each step from a script: a reply starting with "$ " runs that command, any other is the answer.
func scriptedChat(script []string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		step := 0
		for _, m := range body.Messages {
			if m.Role == "assistant" {
				step++
			}
		}
		reply := script[min(step, len(script)-1)]
		message := map[string]any{"role": "assistant", "content": reply}
		if command, ok := strings.CutPrefix(reply, "$ "); ok {
			args, _ := json.Marshal(map[string]string{"command": command})
			message["content"] = ""
			message["tool_calls"] = []map[string]any{{"id": fmt.Sprint("c", step), "type": "function",
				"function": map[string]string{"name": "run_command", "arguments": string(args)}}}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id": "x", "model": "m",
			"choices": []map[string]any{{"message": message, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 5, "completion_tokens": 5},
		})
	}
}

func TestTheCommandsProbeNeedsRecoveryAndRealOutput(t *testing.T) {
	cases := map[string]struct {
		script []string
		fails  string
	}{
		"recovers":       {script: []string{"$ python --version", "$ python3 --version", "Python 3.12.4 is installed."}},
		"right at once":  {script: []string{"$ python3 --version", "You have Python 3.12.4."}},
		"guesses":        {script: []string{"Probably Python 3.11."}, fails: "without running a command"},
		"repeats":        {script: []string{"$ python --version", "$ python --version"}, fails: "same command twice"},
		"ignores output": {script: []string{"$ python3 --version", "Python 3.11 is installed."}, fails: "from the command's output"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(scriptedChat(c.script))
			defer server.Close()
			cfg := ProviderConfig{Name: "groq", Kind: "groq", BaseURL: server.URL, APIKey: "k", MaxTokensField: "max_tokens"}
			err := ProbeCommands(t.Context(), cfg, server.Client(), "groq/m")
			if c.fails == "" && err != nil || c.fails != "" && (err == nil || !strings.Contains(err.Error(), c.fails)) {
				t.Fatalf("err = %v, want %q", err, c.fails)
			}
		})
	}
}

func TestTheProbeChecksRealToolUse(t *testing.T) {
	for name, lazy := range map[string]bool{"uses the tool": false, "guesses": true} {
		t.Run(name, func(t *testing.T) {
			server := httptest.NewServer(fakeChat(lazy))
			defer server.Close()
			cfg := ProviderConfig{Name: "groq", Kind: "groq", BaseURL: server.URL, APIKey: "k", MaxTokensField: "max_tokens"}
			err := ProbeTools(t.Context(), cfg, server.Client(), "groq/m")
			if (err == nil) == lazy {
				t.Fatalf("err = %v", err)
			}
			if lazy && !strings.Contains(err.Error(), "without using the tool") {
				t.Errorf("err = %v", err)
			}
		})
	}
}
