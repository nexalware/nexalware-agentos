package models

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
)

// Settings is the [models] section of nexalware.toml.
type Settings struct {
	Catalog               string                      `toml:"catalog"`
	TimeoutSeconds        int                         `toml:"timeout_seconds"`
	AttemptTimeoutSeconds int                         `toml:"attempt_timeout_seconds"`
	StreamMaxSeconds      int                         `toml:"longest_reply_seconds"`
	FallbackModels        []string                    `toml:"fallback_models"`
	FailureThreshold      int                         `toml:"skip_provider_after_failures"`
	CircuitOpenSeconds    int                         `toml:"skip_provider_for_seconds"`
	OllamaAutoPull        bool                        `toml:"download_missing_ollama_models"`
	Providers             map[string]ProviderSettings `toml:"providers"`
	Voices                map[string]NamedVoice       `toml:"voices"`
	Chat                  []ChatModel                 `toml:"chat"`
	Unavailable           []Unavailable               `toml:"unavailable"`
	MostOutput            *float64                    `toml:"most_per_million_output_tokens"`
}

// Unavailable is a model the owner's engine must not use, e.g. one its provider stopped offering.
type Unavailable struct {
	Model  string `toml:"model"`
	Reason string `toml:"reason"`
}

// NamedVoice is a voice the owner names in nexalware.toml, tried in order.
type NamedVoice struct {
	Use []VoiceSetting `toml:"use"`
}

// VoiceSetting is one voice of a named voice; an empty Model means any model that has it.
type VoiceSetting struct {
	Voice string `toml:"voice"`
	Model string `toml:"model"`
}

// ProviderSettings is one [models.providers.<name>] table.
type ProviderSettings struct {
	Kind             string `toml:"kind"`
	BaseURL          string `toml:"base_url"`
	APIKeyEnv        string `toml:"api_key_env"`
	DefaultMaxTokens int    `toml:"default_max_tokens"`
}

// Resolved is the models section with defaults applied and keys read.
type Resolved struct {
	Catalog          string
	Timeout          time.Duration
	AttemptTimeout   time.Duration
	StreamMax        time.Duration
	FallbackModels   []string
	FailureThreshold int
	CircuitOpen      time.Duration
	OllamaAutoPull   bool
	Providers        []ProviderConfig
	Voices           map[string][]VoiceChoice
	Chat             []ChatModel
	Unavailable      []Unavailable
	MostOutput       float64
}

// kind describes a provider type the engine has an adapter for.
type kind struct {
	baseURL        string
	keyEnv         string
	baseURLEnv     string
	needsKey       bool
	maxTokensField string
}

var kinds = map[string]kind{
	"openai":            {baseURL: "https://api.openai.com/v1", keyEnv: "OPENAI_API_KEY", needsKey: true, maxTokensField: "max_completion_tokens"},
	"groq":              {baseURL: "https://api.groq.com/openai/v1", keyEnv: "GROQ_API_KEY", needsKey: true, maxTokensField: "max_completion_tokens"},
	"anthropic":         {baseURL: "https://api.anthropic.com/v1", keyEnv: "ANTHROPIC_API_KEY", needsKey: true},
	"ollama":            {baseURLEnv: "OLLAMA_BASE_URL", maxTokensField: "max_tokens"},
	"openai_compatible": {maxTokensField: "max_tokens"},
}

// autoDetected are the providers enabled when none are listed, in this order.
var autoDetected = []string{"openai", "groq", "anthropic", "ollama"}

// KnownKinds lists the provider kinds the engine supports.
func KnownKinds() []string {
	names := make([]string, 0, len(kinds))
	for name := range kinds {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Resolve applies defaults, reads keys and validates every provider.
func (s *Settings) Resolve(getenv func(string) string) (Resolved, error) {
	r := Resolved{
		Catalog:          s.Catalog,
		Timeout:          seconds(s.TimeoutSeconds, 60),
		AttemptTimeout:   seconds(s.AttemptTimeoutSeconds, 30),
		StreamMax:        seconds(s.StreamMaxSeconds, 600),
		FallbackModels:   s.FallbackModels,
		FailureThreshold: orZero(s.FailureThreshold, 5),
		CircuitOpen:      seconds(s.CircuitOpenSeconds, 30),
		OllamaAutoPull:   s.OllamaAutoPull,
		Chat:             s.Chat,
		Unavailable:      s.Unavailable,
		MostOutput:       defaultMostOutput,
	}
	if s.MostOutput != nil {
		r.MostOutput = *s.MostOutput
	}
	if r.MostOutput < 0 {
		return Resolved{}, errors.New("models.most_per_million_output_tokens must be zero or more, in US dollars")
	}
	if r.AttemptTimeout > r.Timeout {
		return Resolved{}, errors.New("models.attempt_timeout_seconds must not exceed timeout_seconds")
	}
	voices, err := resolveVoices(s.Voices)
	if err != nil {
		return Resolved{}, err
	}
	r.Voices = voices
	providers := s.Providers
	if len(providers) == 0 {
		providers = map[string]ProviderSettings{}
		for _, name := range autoDetected {
			providers[name] = ProviderSettings{Kind: name}
		}
	}
	names := make([]string, 0, len(providers))
	for name := range providers {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		p, enabled, err := resolveProvider(name, providers[name], getenv)
		if err != nil {
			return Resolved{}, err
		}
		if enabled {
			r.Providers = append(r.Providers, p)
		}
	}
	return r, nil
}

// resolveVoices checks the named voices and turns them into voice choices.
func resolveVoices(named map[string]NamedVoice) (map[string][]VoiceChoice, error) {
	out := make(map[string][]VoiceChoice, len(named))
	for name, nv := range named {
		switch {
		case !voicePattern.MatchString(name):
			return nil, fmt.Errorf("models.voices.%s: the name must be 1-64 letters, digits, - or _", name)
		case len(nv.Use) == 0 || len(nv.Use) > MaxVoicePreferences:
			return nil, fmt.Errorf("models.voices.%s: use must list 1 to %d voices", name, MaxVoicePreferences)
		}
		for _, v := range nv.Use {
			if !voicePattern.MatchString(v.Voice) {
				return nil, fmt.Errorf("models.voices.%s: voice %q must be 1-64 letters, digits, - or _", name, v.Voice)
			}
			out[name] = append(out[name], VoiceChoice{Model: v.Model, Voice: v.Voice})
		}
	}
	return out, nil
}

// resolveProvider resolves one provider and reports whether it is enabled.
func resolveProvider(name string, ps ProviderSettings, getenv func(string) string) (ProviderConfig, bool, error) {
	kindName := orDefault(ps.Kind, name)
	k, ok := kinds[kindName]
	if !ok {
		return ProviderConfig{}, false, fmt.Errorf("provider %q has unknown kind %q", name, kindName)
	}
	key, err := kernel.Secret(getenv, orDefault(ps.APIKeyEnv, k.keyEnv))
	if err != nil {
		return ProviderConfig{}, false, err
	}
	if k.needsKey && key == "" {
		return ProviderConfig{}, false, nil
	}
	baseURL := orDefault(ps.BaseURL, k.baseURL)
	if k.baseURLEnv != "" {
		baseURL = orDefault(getenv(k.baseURLEnv), baseURL)
	}
	if baseURL == "" {
		return ProviderConfig{}, false, nil
	}
	baseURL = strings.TrimRight(baseURL, "/")
	if err := checkBaseURL(name, baseURL, key != ""); err != nil {
		return ProviderConfig{}, false, err
	}
	return ProviderConfig{
		Name:             name,
		Kind:             kindName,
		BaseURL:          baseURL,
		APIKey:           key,
		DefaultMaxTokens: ps.DefaultMaxTokens,
		MaxTokensField:   k.maxTokensField,
	}, true, nil
}

// checkBaseURL refuses to send a credential over plain HTTP, except to the local machine.
func checkBaseURL(name, raw string, sendsKey bool) error {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("provider %q base_url must be an http(s) URL", name)
	}
	if u.Scheme == "http" && sendsKey && !kernel.IsLoopback(u.Hostname()) {
		return fmt.Errorf("provider %q base_url must use https when an API key is sent", name)
	}
	return nil
}

// LoadCatalogFile reads a catalog file, or returns the built-in catalog for an empty path.
func LoadCatalogFile(path string) (*Catalog, error) {
	if path == "" {
		return BuiltinCatalog()
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("cannot read catalog %s: %w", path, err)
	}
	return LoadCatalog(data)
}

// ReadConfigured reads the settings files and returns the resolved models settings and catalog,
// for commands that work without a running engine; others are the engine's other modules, whose
// sections the file may hold.
func ReadConfigured(files kernel.Files, others ...kernel.Module) (Resolved, *Catalog, error) {
	snap, err := kernel.ReadSettings(files, append([]kernel.Module{NewModule()}, others...))
	if err != nil {
		return Resolved{}, nil, err
	}
	resolved, err := snap.Section(moduleName).(*Settings).Resolve(snap.Getenv)
	if err != nil {
		return Resolved{}, nil, err
	}
	catalog, err := resolved.LoadCatalog()
	return resolved, catalog, err
}

// LoadCatalog reads the catalog, then adds the owner's models from nexalware.toml and leaves out
// the ones marked unavailable.
func (r Resolved) LoadCatalog() (*Catalog, error) {
	catalog, err := LoadCatalogFile(r.Catalog)
	if err != nil {
		return nil, err
	}
	return catalog.WithOwner(r.Chat, r.Unavailable)
}

// orZero returns value unless it is zero, else fallback.
func orZero(value, fallback int) int {
	if value == 0 {
		return fallback
	}
	return value
}

// seconds converts a number of seconds, using fallback when unset.
func seconds(value, fallback int) time.Duration {
	return time.Duration(orZero(value, fallback)) * time.Second
}
