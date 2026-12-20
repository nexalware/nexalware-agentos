package models

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
)

const moduleName = "models"

// Module is the models feature of the engine.
type Module struct {
	client  *http.Client
	service *Service

	mu        sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	log       *slog.Logger
	ollama    map[string]*ollamaWatch
	healthy   bool
	base      *built
	described map[string]*driverModels
	following map[*driverhost.Driver]context.CancelFunc
}

// built is what routing is made from.
type built struct {
	resolved  Resolved
	catalog   *Catalog
	providers []Provider
	drivers   []*driverhost.Driver
	health    *Health
	runner    *Runner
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
		ollama:    map[string]*ollamaWatch{},
		described: map[string]*driverModels{},
		following: map[*driverhost.Driver]context.CancelFunc{},
	}
}

// Name returns "models", which is also its nexalware.toml section.
func (m *Module) Name() string {
	return moduleName
}

// DriverKinds returns "model": model drivers join routing as providers.
func (m *Module) DriverKinds() []string {
	return []string{driverhost.KindModel}
}

// Renamed lists the [models] settings that got plainer names.
func (m *Module) Renamed() map[string]string {
	return map[string]string{
		"stream_max_seconds":        "longest_reply_seconds",
		"circuit_failure_threshold": "skip_provider_after_failures",
		"circuit_open_seconds":      "skip_provider_for_seconds",
		"ollama_auto_pull":          "download_missing_ollama_models",
	}
}

// Settings returns an empty [models] section to decode into.
func (m *Module) Settings() any {
	return &Settings{}
}

// Start builds routing from the settings and follows the model drivers.
func (m *Module) Start(ctx context.Context, env kernel.Env) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ctx, m.cancel = context.WithCancel(ctx)
	m.log = env.Log
	b, err := m.build(env)
	if err != nil {
		m.cancel()
		return err
	}
	router := m.router(b)
	m.service = NewService(router, b.runner, b.resolved.StreamMax, env.Log)
	m.commit(b, env)
	if len(router.ProviderNames()) == 0 {
		env.Log.Warn("no providers configured yet; fill in a key in .env, it is picked up on the next request")
	}
	env.Log.Info("models ready", "providers", router.ProviderNames(), "catalog_models", len(router.Catalog().Chat))
	if advice := router.PlanningAdvice(); advice != "" && len(router.ProviderNames()) > 0 {
		env.Log.Warn(advice)
	}
	return nil
}

// Reload swaps in routing built from new settings; calls already running keep the old routing.
func (m *Module) Reload(env kernel.Env) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, err := m.build(env)
	if err != nil {
		return err
	}
	router := m.router(b)
	m.service.Swap(router, b.runner)
	m.commit(b, env)
	env.Log.Info("models reloaded", "providers", router.ProviderNames(), "catalog_models", len(router.Catalog().Chat))
	return nil
}

// build creates the providers, health tracker and runner.
func (m *Module) build(env kernel.Env) (*built, error) {
	resolved, err := env.Settings.(*Settings).Resolve(env.Getenv)
	if err != nil {
		return nil, err
	}
	env.Watch(resolved.Catalog)
	catalog, err := resolved.LoadCatalog()
	if err != nil {
		return nil, err
	}
	providers := make([]Provider, 0, len(resolved.Providers)+len(env.Drivers))
	for _, p := range resolved.Providers {
		providers = append(providers, buildProvider(p, m.client))
	}
	health := NewHealth(resolved.FailureThreshold, resolved.CircuitOpen, nil, env.Log)
	for _, d := range env.Drivers {
		if slices.ContainsFunc(providers, func(p Provider) bool { return p.Name() == d.Name() }) {
			return nil, fmt.Errorf("drivers.%s has the same name as a model provider; rename one of them", d.Name())
		}
		providers = append(providers, NewDriverProvider(d))
		if dm := m.described[d.Name()]; dm == nil || dm.driver != d || d.Status().State != driverhost.Ready {
			health.HoldProvider(d.Name())
		}
	}
	m.superviseOllama(resolved, catalog, health, env)
	runner := NewRunner(health, resolved.Timeout, resolved.AttemptTimeout, env.Log)
	return &built{resolved: resolved, catalog: catalog, providers: providers, drivers: env.Drivers, health: health, runner: runner}, nil
}

// router builds routing from the settings and the models the drivers described.
func (m *Module) router(b *built) *Router {
	var described []*driverModels
	for _, d := range b.drivers {
		if dm := m.described[d.Name()]; dm != nil && dm.driver == d {
			described = append(described, dm)
		}
	}
	return NewRouter(b.providers, b.catalog.withDrivers(described), b.resolved.FallbackModels, m.log).WithVoices(b.resolved.Voices).
		WithMostPerMillionOutput(b.resolved.MostOutput)
}

// commit keeps what routing was built from and follows the drivers it uses. The caller holds m.mu.
func (m *Module) commit(b *built, env kernel.Env) {
	m.base = b
	m.healthy = len(b.providers) > 0
	next := map[*driverhost.Driver]context.CancelFunc{}
	for _, d := range b.drivers {
		if cancel, ok := m.following[d]; ok {
			next[d] = cancel
			delete(m.following, d)
			continue
		}
		ctx, cancel := context.WithCancel(m.ctx)
		next[d] = cancel
		go m.follow(ctx, d, env.Log.With("driver", d.Name()))
	}
	for d, cancel := range m.following {
		cancel()
		if dm := m.described[d.Name()]; dm != nil && dm.driver == d {
			delete(m.described, d.Name())
		}
	}
	m.following = next
}

// follow updates routing whenever a driver's state changes, until ctx ends.
func (m *Module) follow(ctx context.Context, d *driverhost.Driver, log *slog.Logger) {
	changes, stop := d.Watch()
	defer stop()
	for {
		m.driverChanged(ctx, d, log)
		select {
		case <-ctx.Done():
			return
		case <-changes:
		}
	}
}

// driverChanged updates routing after a driver's state changed.
func (m *Module) driverChanged(ctx context.Context, d *driverhost.Driver, log *slog.Logger) {
	if d.Status().State != driverhost.Ready {
		m.hold(ctx, d)
		return
	}
	dm, err := describe(ctx, d)
	if err != nil {
		if ctx.Err() == nil && d.Status().State == driverhost.Ready {
			log.Warn("driver did not list its models; they are skipped until it restarts", "reason", reasonOf(err))
		}
		m.hold(ctx, d)
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() != nil || m.base == nil {
		return
	}
	old := m.described[d.Name()]
	m.described[d.Name()] = dm
	if old == nil || old.driver != d || !dm.same(old) {
		m.service.Swap(m.router(m.base), m.base.runner)
	}
	if !dm.same(old) {
		log.Info("driver models joined routing", "chat_models", len(dm.chat)+len(dm.named),
			"transcription_models", len(dm.transcription), "speech_models", len(dm.speech))
		if len(dm.skipped) > 0 {
			log.Warn("driver listed models that are invalid; they are ignored", "models", dm.skipped)
		}
	}
	if d.Status().State == driverhost.Ready {
		m.base.health.ReleaseProvider(d.Name())
	}
}

// Settled reports whether every ready driver's models have joined routing.
func (m *Module) Settled() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.base == nil {
		return false
	}
	for _, d := range m.base.drivers {
		if d.Status().State != driverhost.Ready {
			continue
		}
		if dm := m.described[d.Name()]; dm == nil || dm.driver != d {
			return false
		}
	}
	return true
}

// hold skips a driver's models on the routing in force.
func (m *Module) hold(ctx context.Context, d *driverhost.Driver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if ctx.Err() == nil && m.base != nil {
		m.base.health.HoldProvider(d.Name())
	}
}

// buildProvider creates the adapter for a provider's kind; Ollama and Anthropic have no audio.
func buildProvider(cfg ProviderConfig, client *http.Client) Provider {
	switch cfg.Kind {
	case "anthropic":
		return NewAnthropic(cfg, client)
	case "ollama":
		return NewOpenAI(cfg, client, cfg.MaxTokensField)
	case "openai":
		if hasResponses(cfg.BaseURL) {
			return NewOpenAIResponses(cfg, client)
		}
	}
	return WithAudio(NewOpenAI(cfg, client, cfg.MaxTokensField))
}

// superviseOllama keeps one supervisor per Ollama provider.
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
