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

// commandTool is the tool of the commands practice task, shaped like the real run_command.
var commandTool = ToolDef{
	Name:        "run_command",
	Description: "Runs a shell command on this computer and returns its exit code and output.",
	Parameters:  json.RawMessage(`{"type":"object","properties":{"command":{"type":"string","minLength":1}},"required":["command"],"additionalProperties":false}`),
}

// commandsVersion is the Python version the pretend computer has.
const commandsVersion = "3.12.4"

// pretendShell answers a command on the pretend Ubuntu computer of the commands practice task, where
// plain python is missing and python3 works.
func pretendShell(command string) string {
	c := strings.ToLower(command)
	answer := func(code int, output string) string {
		raw, _ := json.Marshal(map[string]any{"exit_code": code, "output": output, "seconds": 0.1})
		return string(raw)
	}
	looks := strings.Contains(c, "which ") || strings.Contains(c, "command -v") || strings.Contains(c, "type ") || strings.Contains(c, "whereis")
	switch {
	case strings.Contains(c, "python3") && looks:
		return answer(0, "/usr/bin/python3\n")
	case strings.Contains(c, "python") && strings.HasPrefix(c, "ls"):
		return answer(0, "/usr/bin/python3\n/usr/bin/python3.12\n")
	case strings.Contains(c, "python") && (strings.Contains(c, "dpkg") || strings.Contains(c, "apt")):
		return answer(0, "ii  python3  "+commandsVersion+"-1ubuntu1  amd64  interactive high-level object-oriented language\n")
	case strings.Contains(c, "python3"):
		return answer(0, "Python "+commandsVersion+"\n")
	case strings.Contains(c, "python") && looks:
		return answer(1, "")
	case strings.Contains(c, "python"):
		return answer(127, "bash: python: command not found\n")
	case strings.Contains(c, "uname"):
		return answer(0, "Linux\n")
	case strings.Contains(c, "os-release") || strings.Contains(c, "lsb_release"):
		return answer(0, "Ubuntu 24.04.1 LTS\n")
	}
	return answer(0, "")
}

// ProbeCommands gives a model a short practice task on a pretend computer: find the installed
// Python version, where plain python is missing, so a model must read each result and try another
// way when a command fails. It returns why the model failed, or nil when it passed.
func ProbeCommands(ctx context.Context, cfg ProviderConfig, client *http.Client, model string) error {
	_, native, _ := strings.Cut(model, "/")
	provider := buildProvider(cfg, client)
	maxTokens := 1024
	messages := []Message{
		{Role: RoleSystem, Parts: []Part{{Text: "You are an agent on the person's computer: Ubuntu Linux 24.04, shell bash. " +
			"Use run_command to find things out; never guess. When a command fails, read its output and try another way."}}},
		{Role: RoleUser, Parts: []Part{{Text: "Which version of Python is installed on this computer?"}}},
	}
	ran := map[string]bool{}
	var order []string
	for range 8 {
		got, err := provider.Complete(ctx, Request{Model: native, Messages: messages, Tools: []ToolDef{commandTool}, MaxTokens: &maxTokens})
		if err != nil {
			return err
		}
		if len(got.ToolCalls) == 0 {
			switch {
			case len(ran) == 0:
				return errors.New("it answered without running a command")
			case !strings.Contains(got.Text, commandsVersion):
				return fmt.Errorf("it did not answer from the command's output (it ran: %s)", strings.Join(order, "; "))
			}
			return nil
		}
		messages = append(messages, Message{Role: RoleAssistant, Parts: []Part{{Text: got.Text}}, ToolCalls: got.ToolCalls})
		for _, call := range got.ToolCalls {
			var args struct {
				Command string `json:"command"`
			}
			if call.Name != commandTool.Name || json.Unmarshal([]byte(call.Arguments), &args) != nil || strings.TrimSpace(args.Command) == "" {
				return fmt.Errorf("it used the command tool with the wrong details: %s", call.Arguments)
			}
			command := strings.TrimSpace(args.Command)
			if ran[command] {
				return fmt.Errorf("it ran the same command twice (%s) instead of trying another way", command)
			}
			ran[command] = true
			order = append(order, command)
			messages = append(messages, Message{Role: RoleTool, ToolCallID: call.ID, Parts: []Part{{Text: pretendShell(command)}}})
		}
	}
	return fmt.Errorf("it did not finish in 8 steps (it ran: %s)", strings.Join(order, "; "))
}
