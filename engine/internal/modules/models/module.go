package models

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	agentosv1 "github.com/nexalware/agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/agentos/engine/internal/kernel"
)

const moduleName = "models"

// Module is the models feature of the engine: providers, catalog, routing, voice and Ollama.
type Module struct {
	client  *http.Client
	service *Service

	mu      sync.Mutex
	ctx     context.Context
	cancel  context.CancelFunc
	ollama  map[string]*ollamaWatch
	healthy bool
}

// ollamaWatch is a running Ollama supervisor and the settings it was started with.
type ollamaWatch struct {
	settings   ollamaSettings
	supervisor *OllamaSupervisor
	cancel     context.CancelFunc
}

// ollamaSettings are what a running supervisor depends on; a change starts a new one.
type ollamaSettings struct {
	baseURL  string
	apiKey   string
	autoPull bool
	models   string
}

// NewModule creates the models module.
func NewModule() *Module {
	return &Module{
		client: &http.Client{
			Transport: &http.Transport{
				Proxy:               nil,
				MaxIdleConnsPerHost: 20,
				IdleConnTimeout:     90 * time.Second,
				TLSHandshakeTimeout: 10 * time.Second,
				ForceAttemptHTTP2:   true,
			},
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
		ollama: map[string]*ollamaWatch{},
	}
}

// Name returns "models", which is also its nexalware.toml section.
func (m *Module) Name() string {
	return moduleName
}

// Settings returns an empty [models] section to decode into.
func (m *Module) Settings() any {
	return &Settings{}
}

// Start builds the providers, routing and Ollama supervisors from the settings.
func (m *Module) Start(ctx context.Context, env kernel.Env) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctx, m.cancel = context.WithCancel(ctx)
	router, runner, streamMax, err := m.build(env)
	if err != nil {
		m.cancel()
		return err
	}
	m.service = NewService(router, runner, streamMax, env.Log)
	if len(router.ProviderNames()) == 0 {
		env.Log.Warn("no providers configured yet; fill in a key in .env, it is picked up on the next request")
	}
	env.Log.Info("models ready", "providers", router.ProviderNames(), "catalog_models", len(router.Catalog().Chat))
	return nil
}

// Reload swaps in routing built from new settings; calls already running keep the old routing.
func (m *Module) Reload(env kernel.Env) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	router, runner, _, err := m.build(env)
	if err != nil {
		return err
	}
	m.service.Swap(router, runner)
	env.Log.Info("models reloaded", "providers", router.ProviderNames(), "catalog_models", len(router.Catalog().Chat))
	return nil
}

// build creates providers, a fresh health tracker, the router and the runner.
func (m *Module) build(env kernel.Env) (*Router, *Runner, time.Duration, error) {
	resolved, err := env.Settings.(*Settings).Resolve(env.Getenv)
	if err != nil {
		return nil, nil, 0, err
	}
	env.Watch(resolved.Catalog)
	catalog, err := LoadCatalogFile(resolved.Catalog)
	if err != nil {
		return nil, nil, 0, err
	}
	providers := make([]Provider, 0, len(resolved.Providers))
	for _, p := range resolved.Providers {
		providers = append(providers, buildProvider(p, m.client))
	}
	health := NewHealth(resolved.FailureThreshold, resolved.CircuitOpen, nil, env.Log)
	m.superviseOllama(resolved, catalog, health, env)
	router := NewRouter(providers, catalog, resolved.FallbackModels, env.Log)
	runner := NewRunner(health, resolved.Timeout, resolved.AttemptTimeout, env.Log)
	m.healthy = len(providers) > 0
	return router, runner, resolved.StreamMax, nil
}

// buildProvider creates the adapter for a provider's kind; Ollama and Anthropic have no audio.
func buildProvider(cfg ProviderConfig, client *http.Client) Provider {
	switch cfg.Kind {
	case "anthropic":
		return NewAnthropic(cfg, client)
	case "ollama":
		return NewOpenAI(cfg, client, cfg.MaxTokensField)
	}
	return WithAudio(NewOpenAI(cfg, client, cfg.MaxTokensField))
}

// superviseOllama keeps one supervisor per Ollama provider, moving unchanged ones to the
// new health tracker and replacing those whose settings changed.
func (m *Module) superviseOllama(resolved Resolved, catalog *Catalog, health *Health, env kernel.Env) {
	next := map[string]*ollamaWatch{}
	for _, p := range resolved.Providers {
		if p.Kind != "ollama" {
			continue
		}
		want := ollamaSettings{
			baseURL:  p.BaseURL,
			apiKey:   p.APIKey,
			autoPull: resolved.OllamaAutoPull,
			models:   strings.Join(OllamaModels(catalog, p.Name), ","),
		}
		if w, ok := m.ollama[p.Name]; ok && w.settings == want {
			w.supervisor.SetHealth(health)
			next[p.Name] = w
			delete(m.ollama, p.Name)
			continue
		}
		ctx, cancel := context.WithCancel(m.ctx)
		supervisor := NewOllamaSupervisor(NewOllamaAdmin(p, m.client), catalog, health, want.autoPull, env.Log)
		go supervisor.Run(ctx)
		next[p.Name] = &ollamaWatch{settings: want, supervisor: supervisor, cancel: cancel}
	}
	for _, w := range m.ollama {
		w.cancel()
	}
	m.ollama = next
}

// Register serves the model methods of the protocol.
func (m *Module) Register(r *kernel.Registrar) {
	r.Engine(&rpc{service: m.service}, "ListModels", "Chat", "StreamChat", "Transcribe", "Speak")
}

// Health is degraded until at least one provider is configured.
func (m *Module) Health() kernel.Health {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.healthy {
		return kernel.Health{State: kernel.Degraded, Reason: "no providers configured; fill in a key in .env"}
	}
	return kernel.Health{State: kernel.Ready}
}

// FillStatus adds the configured and supported providers.
func (m *Module) FillStatus(res *agentosv1.StatusResponse) {
	res.Providers = m.service.Router().ProviderNames()
	res.KnownProviders = KnownKinds()
}

// Stop ends the Ollama supervisors.
func (m *Module) Stop(context.Context) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.cancel != nil {
		m.cancel()
	}
	return nil
}

// Service returns the models service, for tests and embedding.
func (m *Module) Service() *Service {
	return m.service
}
