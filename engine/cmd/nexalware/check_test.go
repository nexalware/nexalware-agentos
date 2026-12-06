package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/termui"
)

// fakeProviders serves Groq's model list and an Ollama with qwen3:8b, which uses tools and commands well.
func fakeProviders(t *testing.T) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /groq/v1/models", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[{"id":"openai/gpt-oss-120b","context_window":131072}]}`))
	})
	mux.HandleFunc("GET /api/tags", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"models":[{"name":"qwen3:8b","details":{"parameter_size":"8.2B"}}]}`))
	})
	mux.HandleFunc("POST /api/show", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"capabilities":["completion","tools"],"model_info":{"qwen3.context_length":40960}}`))
	})
	mux.HandleFunc("POST /v1/chat/completions", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Role string `json:"role"`
			} `json:"messages"`
			Tools []struct {
				Function struct {
					Name string `json:"name"`
				} `json:"function"`
			} `json:"tools"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		name, arguments, answer := "weather", `{"city":"Lagos"}`, "It is 31C."
		if len(body.Tools) > 0 && body.Tools[0].Function.Name == "run_command" {
			name, arguments, answer = "run_command", `{"command":"python3 --version"}`, "Python 3.12.4 is installed."
		}
		message := map[string]any{"role": "assistant", "content": "", "tool_calls": []map[string]any{{"id": "c1", "type": "function",
			"function": map[string]string{"name": name, "arguments": arguments}}}}
		if body.Messages[len(body.Messages)-1].Role == "tool" {
			message = map[string]any{"role": "assistant", "content": answer}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "x", "model": "qwen3:8b",
			"choices": []map[string]any{{"message": message, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 5, "completion_tokens": 5}})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

// project makes a folder with nexalware.toml pointing at the fake providers.
func project(t *testing.T, server *httptest.Server) string {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, key := range []string{"OPENAI_API_KEY", "ANTHROPIC_API_KEY", "OLLAMA_BASE_URL"} {
		t.Setenv(key, "")
	}
	t.Setenv("GROQ_API_KEY", "test")
	config := "# my own note\n[models]\n\n[models.providers.groq]\nbase_url = \"" + server.URL + "/groq/v1\"\n\n" +
		"[models.providers.ollama]\nbase_url = \"" + server.URL + "/v1\"\n"
	if err := os.WriteFile("nexalware.toml", []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	return config
}

func TestCheckAddsLocalModelsAndStopsUsingRemovedOnes(t *testing.T) {
	server := fakeProviders(t)
	before := project(t, server)
	var screen bytes.Buffer
	if err := runCheck(termui.NewPlain(&screen), "nexalware.toml", true, false); err != nil {
		t.Fatal(err)
	}
	text := screen.String()
	for _, want := range []string{
		"Heard back from 2 of 2 providers",
		"Groq no longer offers groq/qwen/qwen3.8-27b",
		"ollama/gemma3:4b is on our list but not downloaded",
		"ollama/qwen3:8b passed both",
		"Saved.",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the screen does not say %q:\n%s", want, text)
		}
	}
	after, _ := os.ReadFile("nexalware.toml")
	if !strings.HasPrefix(string(after), before) {
		t.Fatalf("the check changed what was already in the file:\n%s", after)
	}
	files := kernel.Files{Config: "nexalware.toml", Env: ".env", Base: environment()}
	_, catalog, err := models.ReadConfigured(files, otherModules()...)
	if err != nil {
		t.Fatal(err)
	}
	qwen, ok := catalog.Lookup("ollama/qwen3:8b")
	if !ok || qwen.Tier != models.TierSmall || !qwen.Has(models.FeatureTools) || !qwen.Has(models.FeatureCommands) || qwen.ContextWindow != 40960 || qwen.Price == nil {
		t.Errorf("qwen = %+v, listed %v", qwen, ok)
	}
	if _, ok := catalog.Lookup("groq/qwen/qwen3.8-27b"); ok {
		t.Error("the removed model is still used")
	}

	screen.Reset()
	if err := runCheck(termui.NewPlain(&screen), "nexalware.toml", true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(screen.String(), "Everything is up to date") {
		t.Errorf("a second check found more to do:\n%s", screen.String())
	}
}

func TestCheckWithoutATerminalOnlyReports(t *testing.T) {
	server := fakeProviders(t)
	before := project(t, server)
	var screen bytes.Buffer
	if err := runCheck(termui.NewPlain(&screen), "nexalware.toml", false, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(screen.String(), "Nothing saved") || !strings.Contains(screen.String(), "ollama/qwen3:8b") {
		t.Errorf("screen:\n%s", screen.String())
	}
	if after, _ := os.ReadFile("nexalware.toml"); string(after) != before {
		t.Error("the file changed without --yes")
	}
}

func TestCheckExplainsWhatIsMissing(t *testing.T) {
	t.Chdir(t.TempDir())
	var screen bytes.Buffer
	if err := runCheck(termui.NewPlain(&screen), "nexalware.toml", true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(screen.String(), "nexalware agentos init") {
		t.Errorf("screen:\n%s", screen.String())
	}
	_ = os.WriteFile("nexalware.toml", []byte("[models.providers.groq]\n"), 0o644)
	t.Setenv("GROQ_API_KEY", "")
	screen.Reset()
	if err := runCheck(termui.NewPlain(&screen), "nexalware.toml", true, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(screen.String(), "No AI provider is set up yet") {
		t.Errorf("screen:\n%s", screen.String())
	}
}

func TestGuessesNeverPickTheBestLevel(t *testing.T) {
	cases := map[string]models.Tier{
		"groq/openai/gpt-oss-20b": models.TierStandard,
		"openai/gpt-6-mini":       models.TierSmall,
		"groq/allam-2-7b":         models.TierSmall,
	}
	for name, want := range cases {
		if got := guessTier(models.Offered{Model: name}); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
	if got := guessTier(models.Offered{Model: "ollama/big", Local: true, Size: "70.6B"}); got != models.TierStandard {
		t.Errorf("a large local model: %s", got)
	}
}
