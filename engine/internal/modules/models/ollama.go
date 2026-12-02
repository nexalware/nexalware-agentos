package models

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

// Ollama supervision timings.
const (
	OllamaCheckEvery   = 60 * time.Second
	ollamaMissingEvery = 10 * time.Second
	ollamaCallTimeout  = 10 * time.Second
	ollamaPullTimeout  = time.Hour
	ollamaDownloadHint = "start it with `ollama serve`, or install it with `nexalware agentos ollama install`"
)

// OllamaRetryDelays are the waits between checks while Ollama is unreachable, growing to the last.
var OllamaRetryDelays = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second, 60 * time.Second}

// OllamaAdmin calls Ollama's own API, which lives beside its OpenAI-compatible /v1 API.
type OllamaAdmin struct {
	name    string
	root    string
	headers http.Header
	client  *http.Client
}

// NewOllamaAdmin builds the client from the provider's /v1 base URL.
func NewOllamaAdmin(cfg ProviderConfig, client *http.Client) *OllamaAdmin {
	headers := http.Header{}
	if cfg.APIKey != "" {
		headers.Set("Authorization", "Bearer "+cfg.APIKey)
	}
	root := strings.TrimSuffix(strings.TrimRight(cfg.BaseURL, "/"), "/v1")
	return &OllamaAdmin{name: cfg.Name, root: root, headers: headers, client: client}
}

// Installed returns the downloaded models, each also without a ":latest" suffix.
func (a *OllamaAdmin) Installed(ctx context.Context) (map[string]bool, error) {
	var tags struct {
		Models []struct {
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := a.call(ctx, http.MethodGet, "/api/tags", nil, &tags); err != nil {
		return nil, err
	}
	installed := make(map[string]bool, 2*len(tags.Models))
	for _, m := range tags.Models {
		installed[m.Name] = true
		installed[strings.TrimSuffix(m.Name, ":latest")] = true
	}
	return installed, nil
}

// Pull downloads a model and returns once Ollama has verified it.
func (a *OllamaAdmin) Pull(ctx context.Context, model string) error {
	var status struct {
		Status string `json:"status"`
	}
	if err := a.call(ctx, http.MethodPost, "/api/pull", map[string]any{"model": model, "stream": false}, &status); err != nil {
		return err
	}
	if status.Status != "success" {
		return providerError(CodeBadResponse, a.name, "ollama did not finish the download", 0, nil)
	}
	return nil
}

// PullProgress is one step of a download: a status, and bytes done of total while a layer downloads.
type PullProgress struct {
	Status    string
	Completed int64
	Total     int64
}

// PullWithProgress downloads a model, calling progress for each step Ollama reports.
func (a *OllamaAdmin) PullWithProgress(ctx context.Context, model string, progress func(PullProgress)) error {
	resp, err := send(ctx, a.client, a.name, a.root+"/api/pull", a.headers, map[string]any{"model": model, "stream": true})
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 4<<10), maxStreamLine)
	for scanner.Scan() {
		var step struct {
			Status    string `json:"status"`
			Completed int64  `json:"completed"`
			Total     int64  `json:"total"`
			Error     string `json:"error"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &step); err != nil {
			return providerError(CodeBadResponse, a.name, "provider returned an invalid response", 0, err)
		}
		if step.Error != "" {
			return providerError(CodeRejected, a.name, boundedID(step.Error), 0, nil)
		}
		progress(PullProgress{Status: step.Status, Completed: step.Completed, Total: step.Total})
		if step.Status == "success" {
			return nil
		}
	}
	if err := scanner.Err(); err != nil {
		return transportError(ctx, a.name, err)
	}
	return providerError(CodeBadResponse, a.name, "ollama did not finish the download", 0, nil)
}

// Version returns the running Ollama's version.
func (a *OllamaAdmin) Version(ctx context.Context) (string, error) {
	var v struct {
		Version string `json:"version"`
	}
	err := a.call(ctx, http.MethodGet, "/api/version", nil, &v)
	return v.Version, err
}

// Capabilities returns what a downloaded model can do, e.g. "completion" or "vision".
func (a *OllamaAdmin) Capabilities(ctx context.Context, model string) ([]string, error) {
	var details struct {
		Capabilities []string `json:"capabilities"`
	}
	err := a.call(ctx, http.MethodPost, "/api/show", map[string]any{"model": model}, &details)
	return details.Capabilities, err
}

// call sends one request to the native API and decodes the JSON answer.
func (a *OllamaAdmin) call(ctx context.Context, method, path string, payload, out any) error {
	var body []byte
	contentType := ""
	if payload != nil {
		var err error
		if body, err = json.Marshal(payload); err != nil {
			return invalidRequest("request cannot be encoded: %v", err)
		}
		contentType = "application/json"
	}
	resp, err := sendRaw(ctx, a.client, a.name, method, a.root+path, a.headers, contentType, body)
	if err != nil {
		return err
	}
	raw, err := readBody(ctx, a.name, resp, maxResponseBytes)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return providerError(CodeBadResponse, a.name, "provider returned an invalid response", 0, err)
	}
	return nil
}

// ollamaModel is a catalog model served by one Ollama provider.
type ollamaModel struct {
	native      string
	readsImages bool
}

// OllamaModels lists the catalog's models for one Ollama provider, by native name.
func OllamaModels(catalog *Catalog, provider string) []string {
	var names []string
	for _, m := range ollamaModels(catalog, provider) {
		names = append(names, m.native)
	}
	return names
}

// ollamaModels lists the catalog's models for one provider, with whether any listing reads images.
func ollamaModels(catalog *Catalog, provider string) []ollamaModel {
	var found []ollamaModel
	add := func(model string, readsImages bool) {
		prefix, native, _ := strings.Cut(model, "/")
		if prefix != provider {
			return
		}
		i := slices.IndexFunc(found, func(m ollamaModel) bool { return m.native == native })
		if i < 0 {
			found = append(found, ollamaModel{native: native, readsImages: readsImages})
		} else if readsImages {
			found[i].readsImages = true
		}
	}
	for _, m := range catalog.Chat {
		add(m.Model, m.AcceptsImages())
	}
	for _, m := range slices.Concat(catalog.Transcription, catalog.Speech) {
		add(m.Model, false)
	}
	return found
}

// OllamaSupervisor keeps one Ollama server's catalog models installed. While a model is
// missing or Ollama is down, the model is held, so requests skip it and fall back at once.
type OllamaSupervisor struct {
	admin    *OllamaAdmin
	wanted   []ollamaModel
	autoPull bool
	log      *slog.Logger

	mu     sync.Mutex
	health *Health
	held   map[string]bool

	reachable       *bool
	missing         bool
	failedChecks    int
	reportedMissing string
	failedPulls     map[string]bool
	visionChecked   map[string]bool
}

// NewOllamaSupervisor creates a supervisor for the catalog's models of one Ollama provider.
func NewOllamaSupervisor(admin *OllamaAdmin, catalog *Catalog, health *Health, autoPull bool, log *slog.Logger) *OllamaSupervisor {
	return &OllamaSupervisor{
		admin:         admin,
		wanted:        ollamaModels(catalog, admin.name),
		autoPull:      autoPull,
		log:           log.With("provider", admin.name),
		health:        health,
		held:          map[string]bool{},
		failedPulls:   map[string]bool{},
		visionChecked: map[string]bool{},
	}
}

// SetHealth moves the supervisor to a new health tracker, holding the same models there.
func (s *OllamaSupervisor) SetHealth(h *Health) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.health = h
	for model := range s.held {
		h.Hold(model)
	}
}

// Run checks Ollama until ctx ends: every minute while it answers, sooner while it does not.
func (s *OllamaSupervisor) Run(ctx context.Context) {
	if len(s.wanted) == 0 {
		return
	}
	for {
		s.check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(s.nextDelay()):
		}
	}
}

// check looks at Ollama once, pulling missing models when allowed, and reports whether all are ready.
func (s *OllamaSupervisor) check(ctx context.Context) bool {
	callCtx, cancel := context.WithTimeout(ctx, ollamaCallTimeout)
	installed, err := s.admin.Installed(callCtx)
	cancel()
	if ctx.Err() != nil {
		return false
	}
	if err != nil {
		s.markUnreachable(err)
		return false
	}
	s.markReachable()

	var missing []string
	for _, m := range s.wanted {
		if installed[m.native] {
			s.setHeld(m.native, false)
		} else {
			s.setHeld(m.native, true)
			missing = append(missing, m.native)
		}
	}
	if s.autoPull {
		missing = slices.DeleteFunc(missing, func(name string) bool { return s.pull(ctx, name) })
	}
	s.reportMissing(missing)
	s.missing = len(missing) > 0
	for _, m := range s.wanted {
		if m.readsImages && !slices.Contains(missing, m.native) && !s.visionChecked[m.native] {
			s.checkVision(ctx, m.native)
		}
	}
	return len(missing) == 0
}

// nextDelay is the time until the next check: sooner while a model is missing, so a
// model the user downloads is used within seconds.
func (s *OllamaSupervisor) nextDelay() time.Duration {
	if s.reachable != nil && *s.reachable {
		if s.missing {
			return ollamaMissingEvery
		}
		return OllamaCheckEvery
	}
	return OllamaRetryDelays[min(max(s.failedChecks-1, 0), len(OllamaRetryDelays)-1)]
}

// markUnreachable holds every model and reports the outage once.
func (s *OllamaSupervisor) markUnreachable(err error) {
	s.failedChecks++
	for _, m := range s.wanted {
		s.setHeld(m.native, true)
	}
	if s.reachable == nil || *s.reachable {
		s.log.Warn("ollama is unreachable; its models are skipped until it answers; "+ollamaDownloadHint,
			"reason", reasonOf(err))
	}
	s.reachable = new(false)
}

// markReachable reports recovery once.
func (s *OllamaSupervisor) markReachable() {
	if s.reachable != nil && !*s.reachable {
		s.log.Info("ollama is reachable again", "after_checks", s.failedChecks)
	}
	s.reachable = new(true)
	s.failedChecks = 0
}

// pull downloads one model, releasing it once ready, and reports whether it succeeded.
func (s *OllamaSupervisor) pull(ctx context.Context, name string) bool {
	model := s.admin.name + "/" + name
	s.log.Info("downloading ollama model; it is skipped until ready", "model", model)
	started := time.Now()
	pullCtx, cancel := context.WithTimeout(ctx, ollamaPullTimeout)
	err := s.admin.Pull(pullCtx, name)
	cancel()
	if err != nil {
		if ctx.Err() == nil && !s.failedPulls[name] {
			s.log.Warn("ollama model download failed; will retry", "model", model, "reason", reasonOf(err))
		}
		s.failedPulls[name] = true
		return false
	}
	delete(s.failedPulls, name)
	s.setHeld(name, false)
	s.log.Info("ollama model ready", "model", model, "seconds", int(time.Since(started).Seconds()))
	return true
}

// reportMissing logs when the set of missing models changes.
func (s *OllamaSupervisor) reportMissing(missing []string) {
	key := strings.Join(missing, ",")
	if key != "" && key != s.reportedMissing {
		models := make([]string, len(missing))
		for i, name := range missing {
			models[i] = s.admin.name + "/" + name
		}
		hint := "they are downloading and retried every minute"
		if !s.autoPull {
			hint = "download them with `nexalware agentos ollama pull`"
		}
		s.log.Warn("ollama catalog models are not installed and are skipped; "+hint, "models", models)
	}
	s.reportedMissing = key
}

// checkVision warns when the catalog says a model reads images but Ollama disagrees.
func (s *OllamaSupervisor) checkVision(ctx context.Context, name string) {
	callCtx, cancel := context.WithTimeout(ctx, ollamaCallTimeout)
	defer cancel()
	abilities, err := s.admin.Capabilities(callCtx, name)
	if err != nil {
		return
	}
	s.visionChecked[name] = true
	if !slices.Contains(abilities, "vision") {
		s.log.Warn("the catalog says this model reads images but ollama reports no vision",
			"model", s.admin.name+"/"+name, "capabilities", abilities)
	}
}

// setHeld holds or releases one model on the current health tracker.
func (s *OllamaSupervisor) setHeld(name string, held bool) {
	model := s.admin.name + "/" + name
	s.mu.Lock()
	defer s.mu.Unlock()
	if held {
		s.held[model] = true
		s.health.Hold(model)
	} else {
		delete(s.held, model)
		s.health.Release(model)
	}
}

// reasonOf names an error for logs without its details.
func reasonOf(err error) string {
	if e, ok := AsError(err); ok {
		return string(e.Code)
	}
	return "error"
}
