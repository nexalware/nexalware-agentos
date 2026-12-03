package models

import (
	"log/slog"
	"slices"
	"testing"
)

func TestAgentAliasPrefersHelperLeadersThenToolModels(t *testing.T) {
	tools, both := []string{FeatureTools}, []string{FeatureTools, FeatureHelpers}
	catalog := &Catalog{Chat: []ChatModel{
		{Model: "alpha/top", Tier: TierFrontier, ContextWindow: 100_000, Features: tools},
		{Model: "beta/top", Tier: TierFrontier, ContextWindow: 100_000, Features: both},
		{Model: "alpha/std", Tier: TierStandard, ContextWindow: 100_000, Features: tools},
		{Model: "beta/std", Tier: TierStandard, ContextWindow: 100_000, Features: both},
		{Model: "gamma/std", Tier: TierStandard, ContextWindow: 100_000, Features: both},
		{Model: "alpha/tiny", Tier: TierSmall, ContextWindow: 100_000, Features: tools},
		{Model: "beta/plain", Tier: TierStandard, ContextWindow: 100_000},
	}}
	router := NewRouter(providers(&fake{name: "alpha"}, &fake{name: "beta"}), catalog, nil, slog.New(slog.DiscardHandler))

	routes, err := router.Plan(AgentAlias, Needs{Tools: true}, nil, false)

	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range routes {
		got = append(got, r.Model)
	}
	want := []string{"beta/std", "beta/top", "alpha/std", "alpha/top", "alpha/tiny"}
	if !slices.Equal(got, want) {
		t.Fatalf("routes = %v, want %v", got, want)
	}
}

func TestAgentAliasWorksWithoutHelperLeadersAndForChat(t *testing.T) {
	catalog := &Catalog{Chat: []ChatModel{
		{Model: "alpha/plain", Tier: TierStandard, ContextWindow: 100_000},
		{Model: "alpha/tools", Tier: TierSmall, ContextWindow: 100_000, Features: []string{FeatureTools}},
	}}
	router := NewRouter(providers(&fake{name: "alpha"}), catalog, nil, slog.New(slog.DiscardHandler))

	routes, err := router.Plan(AgentAlias, Needs{}, nil, false)

	if err != nil || len(routes) != 1 || routes[0].Model != "alpha/tools" {
		t.Fatalf("routes = %v, err = %v", routes, err)
	}
	if _, err := router.Plan("nexalware/agents", Needs{}, nil, false); err == nil {
		t.Fatal("a misspelt alias was accepted")
	}
}
