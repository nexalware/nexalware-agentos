package models

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

// Runner tries routes in order under one deadline.
type Runner struct {
	health         *Health
	timeout        time.Duration
	attemptTimeout time.Duration
	log            *slog.Logger
}

// NewRunner creates a runner; attemptTimeout 0 lets each attempt use the whole deadline.
func NewRunner(health *Health, timeout, attemptTimeout time.Duration, log *slog.Logger) *Runner {
	return &Runner{health: health, timeout: timeout, attemptTimeout: attemptTimeout, log: log}
}

// attempt makes one call with its context, route and 1-based position.
type attempt[T any] func(ctx context.Context, route Route, position int) (T, error)

// run calls each route until one succeeds and returns its index and result.
func run[T any](ctx context.Context, r *Runner, routes []Route, call attempt[T]) (int, T, error) {
	var zero T
	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	var lastErr error
	var fromProvider, reason string

	for i, route := range routes {
		name := route.Provider.Name()
		if fromProvider != "" {
			r.log.Warn("falling back to next model", "from_provider", fromProvider,
				"to_provider", name, "to_model", route.Model, "reason", reason)
		}
		if skip := r.health.SkipReason(name, route.Model); skip != "" {
			fromProvider, reason, lastErr = name, skip, skipError(name, skip, r.health.Wait(name, route.Model))
			continue
		}

		attemptCtx := ctx
		var stop context.CancelFunc = func() {}
		if i < len(routes)-1 && r.attemptTimeout > 0 {
			attemptCtx, stop = context.WithDeadline(ctx, earliest(deadline, time.Now().Add(r.attemptTimeout)))
		}
		result, err := call(attemptCtx, route, i+1)
		timedOut := attemptCtx.Err() == context.DeadlineExceeded
		stop()
		if err == nil {
			r.health.RecordSuccess(name)
			return i, result, nil
		}
		if ctx.Err() == context.Canceled {
			return i, zero, ctx.Err()
		}
		providerErr, ok := AsError(err)
		if !ok && timedOut {
			providerErr = providerError(CodeTimeout, name, "provider timed out", 0, err)
		}
		if providerErr == nil {
			return i, zero, err
		}
		r.health.RecordFailure(name, route.Model, providerErr)
		if providerErr.Detail != "" {
			r.log.Warn("provider refused the call", "provider", name, "model", route.Model,
				"code", string(providerErr.Code), "provider_reason", providerErr.Detail)
		}
		if !providerErr.Retryable || !time.Now().Before(deadline) || i == len(routes)-1 {
			return i, zero, providerErr
		}
		fromProvider, reason, lastErr = name, string(providerErr.Code), providerErr
	}
	if lastErr == nil {
		return 0, zero, errors.New("no routes to try")
	}
	return len(routes) - 1, zero, lastErr
}

// skipError is the error a caller sees when the last candidate was skipped.
func skipError(provider, reason string, wait time.Duration) *Error {
	switch reason {
	case SkipRateLimited:
		return providerError(CodeRateLimited, provider, "provider rate limit reached", wait, nil)
	case SkipNotReady:
		return providerError(CodeUpstreamNotFound, provider, "model is not ready yet", 0, nil)
	case SkipNotOffered:
		return providerError(CodeUpstreamNotFound, provider, notOfferedMessage, wait, nil)
	}
	return providerError(CodeUnavailable, provider, "provider is failing; calls paused", wait, nil)
}

// earliest returns the earlier of two times.
func earliest(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}
