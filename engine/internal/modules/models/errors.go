package models

import (
	"errors"
	"fmt"
	"time"
)

// Code is a stable, machine-readable error code shared by every SDK.
type Code string

// Error codes.
const (
	CodeInvalidRequest   Code = "invalid_request"
	CodeModelNotFound    Code = "model_not_found"
	CodeTimeout          Code = "upstream_timeout"
	CodeUnavailable      Code = "upstream_unavailable"
	CodeRateLimited      Code = "upstream_rate_limited"
	CodeAuthFailed       Code = "upstream_auth_failed"
	CodeUpstreamNotFound Code = "upstream_model_not_found"
	CodeRejected         Code = "upstream_rejected"
	CodeBadResponse      Code = "upstream_bad_response"
	CodeLimitExceeded    Code = "limit_exceeded"
	CodeBusy             Code = "engine_busy"
	CodeMemoryDown       Code = "memory_unavailable"
	CodeMemoryOff        Code = "memory_off"
	CodeActionsDown      Code = "actions_unavailable"
)

// Error is a failure the caller can act on.
type Error struct {
	Code         Code
	Provider     string
	Message      string
	Retryable    bool
	TripsCircuit bool
	RetryAfter   time.Duration
	NotOffered   bool
	SkipModelFor time.Duration
	PlanLimit    bool
	PlanAllowed  int
	PlanAsked    int
	ReadsAtMost  int64
	NeedsTokens  int64
	ForDeveloper string
	Detail       string
	Err          error
}

// Error returns the client-safe message, prefixed with the provider unless it is written for the person.
func (e *Error) Error() string {
	if e.Provider == "" || e.ForDeveloper != "" {
		return e.Message
	}
	return fmt.Sprintf("%s: %s", e.Provider, e.Message)
}

// Unwrap returns the underlying cause, for logs and errors.Is.
func (e *Error) Unwrap() error {
	return e.Err
}

// AsError returns err as an *Error when it is one.
func AsError(err error) (*Error, bool) {
	var e *Error
	ok := errors.As(err, &e)
	return e, ok
}

// invalidRequest reports a request that can never succeed as sent.
func invalidRequest(format string, args ...any) *Error {
	return &Error{Code: CodeInvalidRequest, Message: fmt.Sprintf(format, args...)}
}

// modelNotFound reports a model or alias that is not configured.
func modelNotFound(format string, args ...any) *Error {
	return &Error{Code: CodeModelNotFound, Message: fmt.Sprintf(format, args...)}
}

// providerError builds a provider failure with the retry rules of its code.
func providerError(code Code, provider, message string, retryAfter time.Duration, cause error) *Error {
	e := &Error{
		Code:         code,
		Provider:     provider,
		Message:      message,
		Retryable:    true,
		TripsCircuit: true,
		RetryAfter:   retryAfter,
		Err:          cause,
	}
	switch code {
	case CodeRateLimited, CodeUpstreamNotFound:
		e.TripsCircuit = false
	case CodeRejected:
		e.Retryable = false
		e.TripsCircuit = false
	}
	return e
}
