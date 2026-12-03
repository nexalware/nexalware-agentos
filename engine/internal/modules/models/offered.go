package models

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"
)

// Offered is a chat model a provider offers now.
//
// Fields:
//
//	Model: The full name, <provider>/<model>.
//	ContextWindow: Tokens it reads at once, or 0 when the provider does not say.
//	Tools: Whether it can use tools, when the provider says (Ollama does); nil when unknown.
//	Images: It reads images, when the provider says.
//	Size: For local models, its size in parameters as the provider writes it, e.g. "8.2B".
type Offered struct {
	Model         string
	ContextWindow int64
	Tools         *bool
	Images        bool
	Size          string
	Local         bool
}

// notChat matches model names that are not chat models: embeddings, audio, images, moderation.
var notChat = regexp.MustCompile(`(?i)(embed|whisper|tts|transcribe|dall-e|image|moderation|guard|realtime|audio|search|computer-use|rerank|orpheus|playai|distil)`)

// ListOffered asks one provider which chat models it offers now.
func ListOffered(ctx context.Context, cfg ProviderConfig, client *http.Client) ([]Offered, error) {
	switch cfg.Kind {
	case "ollama":
		return listOllama(ctx, cfg, client)
	case "anthropic":
		return listAnthropic(ctx, cfg, client)
	}
	return listOpenAI(ctx, cfg, client)
}

// listOpenAI reads GET /models from OpenAI, Groq and OpenAI-compatible servers.
func listOpenAI(ctx context.Context, cfg ProviderConfig, client *http.Client) ([]Offered, error) {
	headers := http.Header{}
	if cfg.APIKey != "" {
		headers.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	var list struct {
		Data []struct {
			ID            string `json:"id"`
			ContextWindow int64  `json:"context_window"`
			Active        *bool  `json:"active"`
		} `json:"data"`
	}
	if err := getJSON(ctx, client, cfg.Name, strings.TrimRight(cfg.BaseURL, "/")+"/models", headers, &list); err != nil {
		return nil, err
	}
	var out []Offered
	for _, m := range list.Data {
		if notChat.MatchString(m.ID) || (m.Active != nil && !*m.Active) {
			continue
		}
		out = append(out, Offered{Model: cfg.Name + "/" + m.ID, ContextWindow: m.ContextWindow})
	}
	return sorted(out), nil
}

// listAnthropic reads GET /models from Anthropic.
func listAnthropic(ctx context.Context, cfg ProviderConfig, client *http.Client) ([]Offered, error) {
	headers := http.Header{}
	headers.Set("x-api-key", cfg.APIKey)
	headers.Set("anthropic-version", AnthropicVersion)
	var list struct {
		Data []struct {
			ID             string `json:"id"`
			MaxInputTokens int64  `json:"max_input_tokens"`
		} `json:"data"`
	}
	if err := getJSON(ctx, client, cfg.Name, strings.TrimRight(cfg.BaseURL, "/")+"/models?limit=1000", headers, &list); err != nil {
		return nil, err
	}
	out := make([]Offered, 0, len(list.Data))
	for _, m := range list.Data {
		out = append(out, Offered{Model: cfg.Name + "/" + m.ID, ContextWindow: m.MaxInputTokens, Images: true})
	}
	return sorted(out), nil
}

// listOllama reads the downloaded models and asks Ollama what each can do.
func listOllama(ctx context.Context, cfg ProviderConfig, client *http.Client) ([]Offered, error) {
	admin := NewOllamaAdmin(cfg, client)
	var tags struct {
		Models []struct {
			Name    string `json:"name"`
			Details struct {
				ParameterSize string `json:"parameter_size"`
			} `json:"details"`
		} `json:"models"`
	}
	if err := admin.call(ctx, http.MethodGet, "/api/tags", nil, &tags); err != nil {
		return nil, err
	}
	var out []Offered
	for _, m := range tags.Models {
		if notChat.MatchString(m.Name) {
			continue
		}
		var show struct {
			Capabilities []string       `json:"capabilities"`
			ModelInfo    map[string]any `json:"model_info"`
		}
		if err := admin.call(ctx, http.MethodPost, "/api/show", map[string]string{"model": m.Name}, &show); err != nil {
			return nil, err
		}
		if !slices.Contains(show.Capabilities, "completion") {
			continue
		}
		tools := slices.Contains(show.Capabilities, "tools")
		o := Offered{
			Model:  cfg.Name + "/" + strings.TrimSuffix(m.Name, ":latest"),
			Tools:  &tools,
			Images: slices.Contains(show.Capabilities, "vision"),
			Size:   m.Details.ParameterSize,
			Local:  true,
		}
		for key, value := range show.ModelInfo {
			if n, ok := value.(float64); ok && strings.HasSuffix(key, ".context_length") {
				o.ContextWindow = int64(n)
			}
		}
		out = append(out, o)
	}
	return sorted(out), nil
}

// sorted orders models by name, so the same offer always reads the same.
func sorted(list []Offered) []Offered {
	slices.SortFunc(list, func(a, b Offered) int { return strings.Compare(a.Model, b.Model) })
	return list
}

// getJSON sends a GET and decodes the JSON body of a 200 response.
func getJSON(ctx context.Context, client *http.Client, provider, url string, headers http.Header, out any) error {
	resp, err := sendRaw(ctx, client, provider, http.MethodGet, url, headers, "", nil)
	if err != nil {
		return err
	}
	raw, err := readBody(ctx, provider, resp, maxResponseBytes)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return providerError(CodeBadResponse, provider, "provider returned an invalid model list", 0, err)
	}
	return nil
}

// probeTool is the tool of the practice task.
var probeTool = ToolDef{
	Name:        "weather",
	Description: "Returns the current temperature in a city.",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"city":{"type":"string"}},"required":["city"],"additionalProperties":false}`),
}

// ProbeTools gives a model one short practice task: call a tool with the right argument, then
// answer from its result. It returns why the model failed, or nil when it passed.
func ProbeTools(ctx context.Context, cfg ProviderConfig, client *http.Client, model string) error {
	_, native, _ := strings.Cut(model, "/")
	provider := buildProvider(cfg, client)
	maxTokens := 1024
	messages := []Message{
		{Role: RoleSystem, Parts: []Part{{Text: "You answer weather questions. Always use the weather tool; never guess."}}},
		{Role: RoleUser, Parts: []Part{{Text: "What is the temperature in Lagos right now?"}}},
	}
	first, err := provider.Complete(ctx, Request{Model: native, Messages: messages, Tools: []ToolDef{probeTool}, MaxTokens: &maxTokens})
	if err != nil {
		return err
	}
	if len(first.ToolCalls) != 1 || first.ToolCalls[0].Name != "weather" {
		return errors.New("it answered without using the tool")
	}
	call := first.ToolCalls[0]
	var args struct {
		City string `json:"city"`
	}
	if json.Unmarshal([]byte(call.Arguments), &args) != nil || !strings.Contains(strings.ToLower(args.City), "lagos") {
		return fmt.Errorf("it used the tool with the wrong details: %s", call.Arguments)
	}
	messages = append(messages,
		Message{Role: RoleAssistant, Parts: []Part{{Text: first.Text}}, ToolCalls: first.ToolCalls},
		Message{Role: RoleTool, ToolCallID: call.ID, Parts: []Part{{Text: `{"city":"Lagos","temp_c":31}`}}},
	)
	second, err := provider.Complete(ctx, Request{Model: native, Messages: messages, Tools: []ToolDef{probeTool}, MaxTokens: &maxTokens})
	if err != nil {
		return err
	}
	if !strings.Contains(second.Text, "31") {
		return errors.New("it did not use the tool's answer")
	}
	return nil
}
