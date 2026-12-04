package models

import (
	"log/slog"
	"slices"
	"testing"
)

func TestAgentAliasPrefersCrewAgentLeadersThenToolModels(t *testing.T) {
	tools, both := []string{FeatureTools}, []string{FeatureTools, FeatureCrewAgents}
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

func TestAgentAliasWorksWithoutCrewAgentLeadersAndForChat(t *testing.T) {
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

func TestCommandsPreferModelsThatPassedTheCommandsTestCheapestFirst(t *testing.T) {
	tools, commands := []string{FeatureTools}, []string{FeatureTools, FeatureCommands}
	price := func(in, out float64) *Price { return &Price{Input: in, Output: out} }
	catalog := &Catalog{Chat: []ChatModel{
		{Model: "alpha/std-dear", Tier: TierStandard, ContextWindow: 100_000, Features: commands, Price: price(3, 15)},
		{Model: "alpha/std-weak", Tier: TierStandard, ContextWindow: 100_000, Features: tools, Price: price(0.1, 0.1)},
		{Model: "alpha/std-cheap", Tier: TierStandard, ContextWindow: 100_000, Features: commands, Price: price(0.5, 1)},
		{Model: "alpha/top", Tier: TierFrontier, ContextWindow: 100_000, Features: tools, Price: price(5, 25)},
		{Model: "alpha/tiny", Tier: TierSmall, ContextWindow: 100_000, Features: commands, Price: price(0.1, 0.5)},
	}}
	router := NewRouter(providers(&fake{name: "alpha"}), catalog, nil, slog.New(slog.DiscardHandler))
	names := func(model string, needs Needs, downgrade bool) []string {
		routes, err := router.Plan(model, needs, nil, downgrade)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range routes {
			got = append(got, r.Model)
		}
		return got
	}
	cases := []struct {
		model     string
		needs     Needs
		downgrade bool
		want      []string
	}{
		{AgentAlias, Needs{Tools: true, Commands: true}, false, []string{"alpha/std-cheap", "alpha/std-dear", "alpha/tiny", "alpha/std-weak", "alpha/top"}},
		{AgentAlias, Needs{Tools: true}, false, []string{"alpha/std-dear", "alpha/std-weak", "alpha/std-cheap", "alpha/top", "alpha/tiny"}},
		{"nexalware/standard", Needs{Tools: true, Commands: true}, true, []string{"alpha/std-cheap", "alpha/std-dear", "alpha/std-weak", "alpha/tiny"}},
	}
	for _, c := range cases {
		if got := names(c.model, c.needs, c.downgrade); !slices.Equal(got, c.want) {
			t.Errorf("%s %+v: routes = %v, want %v", c.model, c.needs, got, c.want)
		}
	}
}
