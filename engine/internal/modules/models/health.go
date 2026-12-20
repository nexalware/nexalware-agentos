package models

import (
	"log/slog"
	"sync"
	"time"
)

// Skip reasons returned by Health.SkipReason.
const (
	SkipCircuitOpen = "circuit_open"
	SkipRateLimited = "rate_limited"
	SkipNotReady    = "not_ready"
	SkipNotOffered  = "not_offered"
	SkipFaulty      = "faulty"
)

const notOfferedMessage = "provider does not offer this model; run `nexalware agentos models check` to update nexalware.toml"

const (
	maxPausedModels = 1024
	notOfferedFor   = 15 * time.Minute
)

// Health decides which candidates to skip without calling them.
type Health struct {
	mu        sync.Mutex
	threshold int
	openFor   time.Duration
	now       func() time.Time
	log       *slog.Logger
	circuits  map[string]*circuit
	paused    map[string]time.Time
	missing   map[string]time.Time
	faulty    map[string]time.Time
	held      map[string]bool
	down      map[string]bool
}

// circuit is one provider's breaker state.
type circuit struct {
	failures     int
	openUntil    time.Time
	probeStarted time.Time
}

// NewHealth creates a tracker; now may be nil to use the wall clock.
func NewHealth(threshold int, openFor time.Duration, now func() time.Time, log *slog.Logger) *Health {
	if now == nil {
		now = time.Now
	}
	return &Health{
		threshold: threshold,
		openFor:   openFor,
		now:       now,
		log:       log,
		circuits:  map[string]*circuit{},
		paused:    map[string]time.Time{},
		missing:   map[string]time.Time{},
		faulty:    map[string]time.Time{},
		held:      map[string]bool{},
		down:      map[string]bool{},
	}
}

// SkipReason says why a candidate must be skipped, or "" to call it.
func (h *Health) SkipReason(provider, model string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.held[model] || h.down[provider] {
		return SkipNotReady
	}
	now := h.now()
	if until, ok := h.missing[model]; ok {
		if now.Before(until) {
			return SkipNotOffered
		}
		delete(h.missing, model)
	}
	if until, ok := h.faulty[model]; ok {
		if now.Before(until) {
			return SkipFaulty
		}
		delete(h.faulty, model)
	}
	if until, ok := h.paused[model]; ok {
		if now.Before(until) {
			return SkipRateLimited
		}
		delete(h.paused, model)
	}
	c := h.circuits[provider]
	if c == nil || c.openUntil.IsZero() {
		return ""
	}
	if now.Before(c.openUntil) {
		return SkipCircuitOpen
	}
	if !c.probeStarted.IsZero() && now.Sub(c.probeStarted) < h.openFor {
		return SkipCircuitOpen
	}
	c.probeStarted = now
	return ""
}

// Wait returns how long a missing model, rate-limit pause or open circuit still skips a model; 0 if none.
func (h *Health) Wait(provider, model string) time.Duration {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if until, ok := h.missing[model]; ok && now.Before(until) {
		return until.Sub(now)
	}
	if until, ok := h.faulty[model]; ok && now.Before(until) {
		return until.Sub(now)
	}
	if until, ok := h.paused[model]; ok && now.Before(until) {
		return until.Sub(now)
	}
	if c := h.circuits[provider]; c != nil && now.Before(c.openUntil) {
		return c.openUntil.Sub(now)
	}
	return 0
}

// RecordSuccess closes the provider's circuit and forgets its faults.
func (h *Health) RecordSuccess(provider string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	c := h.circuits[provider]
	delete(h.circuits, provider)
	if c != nil && !c.openUntil.IsZero() {
		h.log.Info("circuit closed", "provider", provider)
	}
}

// RecordFailure counts a failed call.
func (h *Health) RecordFailure(provider, model string, err *Error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	now := h.now()
	if err.NotOffered {
		if until, ok := h.missing[model]; !ok || !now.Before(until) {
			h.log.Warn("the provider says it does not offer this model, so it is skipped for a while; "+
				"run `nexalware agentos models check` to update nexalware.toml",
				"provider", provider, "model", model, "skip_minutes", notOfferedFor.Minutes())
		}
		dropExpired(h.missing, now)
		if _, ok := h.missing[model]; ok || len(h.missing) < maxPausedModels {
			h.missing[model] = now.Add(notOfferedFor)
		}
		return
	}
	if err.SkipModelFor > 0 {
		dropExpired(h.faulty, now)
		if _, ok := h.faulty[model]; ok || len(h.faulty) < maxPausedModels {
			h.faulty[model] = now.Add(err.SkipModelFor)
		}
		return
	}
	if err.Code == CodeRateLimited {
		if err.RetryAfter > 0 {
			h.pause(model, now.Add(err.RetryAfter), now)
		}
		return
	}
	if !err.TripsCircuit {
		return
	}
	c := h.circuits[provider]
	if c == nil {
		c = &circuit{}
		h.circuits[provider] = c
	}
	c.failures++
	probeFailed := !c.probeStarted.IsZero()
	if c.failures < h.threshold && !probeFailed && err.RetryAfter == 0 {
		return
	}
	openFor := h.openFor
	if err.RetryAfter > 0 {
		openFor = err.RetryAfter
	}
	c.openUntil = now.Add(openFor)
	c.probeStarted = time.Time{}
	h.log.Warn("circuit opened", "provider", provider, "failures", c.failures,
		"reason", string(err.Code), "open_seconds", openFor.Seconds())
}

// Hold skips a model until Release, e.g. while it is being downloaded.
func (h *Health) Hold(model string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.held[model] = true
}

// Release lets a held or missing model be called again, e.g. once it is downloaded.
func (h *Health) Release(model string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.held, model)
	delete(h.missing, model)
}

// HoldProvider skips every model of a provider until ReleaseProvider, e.g. while its driver restarts.
func (h *Health) HoldProvider(provider string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.down[provider] = true
}

// ReleaseProvider lets a held provider's models be called again.
func (h *Health) ReleaseProvider(provider string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.down, provider)
}

// pause skips a model until a time, dropping expired pauses to bound memory.
func (h *Health) pause(model string, until, now time.Time) {
	dropExpired(h.paused, now)
	if len(h.paused) < maxPausedModels {
		h.paused[model] = until
	}
}

// dropExpired forgets passed times once a map reaches its bound.
func dropExpired(times map[string]time.Time, now time.Time) {
	if len(times) < maxPausedModels {
		return
	}
	for m, t := range times {
		if !t.After(now) {
			delete(times, m)
		}
	}
}
