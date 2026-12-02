package models

import (
	"context"
	"iter"
)

// Provider is the contract every model provider adapter fulfils.
type Provider interface {
	Name() string
	Complete(ctx context.Context, req Request) (Completion, error)
	Stream(ctx context.Context, req Request) iter.Seq2[Event, error]
}

// ProviderConfig is one provider's validated settings.
type ProviderConfig struct {
	Name             string
	Kind             string
	BaseURL          string
	APIKey           string
	DefaultMaxTokens int
	MaxTokensField   string
}
