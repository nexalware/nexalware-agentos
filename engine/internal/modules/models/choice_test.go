package models

import (
	"log/slog"
	"strings"
	"testing"
)

func everyProvider(c *Catalog) []Provider {
	var out []Provider
	seen := map[string]bool{}
	for _, m := range c.Chat {
		if !seen[m.provider()] {
			seen[m.provider()] = true
			out = append(out, &fake{name: m.provider()})
		}
	}
	return out
}

func TestVeryExpensiveModelsAreNeverChosenWithoutBeingNamed(t *testing.T) {
	catalog, err := BuiltinCatalog()
	if err != nil {
		t.Fatal(err)
	}
	catalog.Chat = append(catalog.Chat,
		ChatModel{Model: "anthropic/new-and-dear", Tier: TierFrontier, ContextWindow: 1_000_000, Inputs: []string{"text", "image"},
			Features: []string{FeatureTools, FeatureCrewAgents, FeatureWebSearch, FeatureCommands}, Price: &Price{Input: 5, Output: 26}},
		ChatModel{Model: "anthropic/dear-when-long", Tier: TierStandard, ContextWindow: 1_000_000, Inputs: []string{"text", "image"},
			Features: []string{FeatureTools, FeatureCrewAgents}, Price: &Price{Input: 1, Output: 2, LongPromptOver: 1, Long: &Price{Output: 30}}})
	router := NewRouter(everyProvider(catalog), catalog, nil, slog.New(slog.DiscardHandler))
	starts := []string{AgentAlias, LeadAlias, "nexalware/frontier", "nexalware/standard", "nexalware/small"}
	for _, m := range catalog.Chat {
		starts = append(starts, m.Model)
	}
	for _, start := range starts {
		for _, needs := range []Needs{{}, {Tools: true}, {Tools: true, Commands: true, Priced: true}, {WebSearch: true}, {Images: true}} {
			for _, downgrade := range []bool{true, false} {
				routes, err := router.Plan(start, needs, nil, downgrade)
				if err != nil {
					continue
				}
				for _, route := range routes {
					m, _ := catalog.Lookup(route.Model)
					if route.Model != start && (m.Tier == TierPremium || m.Price.dearest() > defaultMostOutput) {
						t.Fatalf("%s (%+v) chose %s by itself", start, needs, route.Model)
					}
				}
			}
		}
	}
	if fable, ok := catalog.Lookup("anthropic/claude-fable-5-2"); !ok || fable.Tier != TierPremium {
		t.Fatalf("fable = %+v", fable)
	}
	for _, named := range []string{"anthropic/claude-fable-5-2", "anthropic/new-and-dear"} {
		if routes, err := router.Plan(named, Needs{Tools: true}, nil, false); err != nil || routes[0].Model != named {
			t.Fatalf("a named model must be used: %v, %v", routes, err)
		}
	}
	if _, err := router.Plan("nexalware/premium", Needs{}, nil, false); err == nil || !strings.Contains(err.Error(), "only by name") {
		t.Fatalf("err = %v", err)
	}
}

func TestLeadingUsesTheStrongestAndSimpleWorkTheStandardModel(t *testing.T) {
	catalog, err := BuiltinCatalog()
	if err != nil {
		t.Fatal(err)
	}
	first := func(model string, names ...string) string {
		var made []Provider
		for _, name := range names {
			made = append(made, &fake{name: name})
		}
		routes, err := NewRouter(made, catalog, nil, slog.New(slog.DiscardHandler)).Plan(model, Needs{Tools: true, Commands: true}, nil, false)
		if err != nil {
			t.Fatal(err)
		}
		return routes[0].Model
	}
	for _, c := range []struct{ got, want string }{
		{first(LeadAlias, "anthropic", "groq"), "anthropic/claude-opus-5-5"},
		{first(LeadAlias, "groq"), "groq/openai/gpt-oss-120b"},
		{first(AgentAlias, "anthropic"), "anthropic/claude-sonnet-5-5"},
		{first(AgentAlias, "anthropic", "groq"), "groq/openai/gpt-oss-120b"},
	} {
		if c.got != c.want {
			t.Errorf("got %s, want %s", c.got, c.want)
		}
	}
}

func TestTheOwnerSetsTheDearestModelAndIsToldWhenItBlocksAll(t *testing.T) {
	catalog := &Catalog{Chat: []ChatModel{{Model: "alpha/dear", Tier: TierStandard, ContextWindow: 100_000,
		Features: []string{FeatureTools}, Price: &Price{Input: 5, Output: 30}}}}
	router := NewRouter(providers(&fake{name: "alpha"}), catalog, nil, slog.New(slog.DiscardHandler))
	_, err := router.Plan(AgentAlias, Needs{Tools: true}, nil, false)
	if err == nil || !strings.Contains(err.Error(), "alpha/dear") || !strings.Contains(err.Error(), "most_per_million_output_tokens") {
		t.Fatalf("err = %v", err)
	}
	if routes, err := router.WithMostPerMillionOutput(30).Plan(AgentAlias, Needs{Tools: true}, nil, false); err != nil || len(routes) != 1 {
		t.Fatalf("routes = %v, err = %v", routes, err)
	}
	none := func(string) string { return "" }
	thirty, minus := 30.0, -1.0
	if r, err := (&Settings{MostOutput: &thirty}).Resolve(none); err != nil || r.MostOutput != 30 {
		t.Errorf("resolved %v, %v", r.MostOutput, err)
	}
	if r, err := (&Settings{}).Resolve(none); err != nil || r.MostOutput != defaultMostOutput {
		t.Errorf("default %v, %v", r.MostOutput, err)
	}
	if _, err := (&Settings{MostOutput: &minus}).Resolve(none); err == nil {
		t.Error("a negative price limit was accepted")
	}
}

func TestDevelopersAreToldWhenTheirModelsAreWeakAtPlanning(t *testing.T) {
	catalog, err := BuiltinCatalog()
	if err != nil {
		t.Fatal(err)
	}
	advice := func(provider string) string {
		return PlanningAdvice(catalog, defaultMostOutput, func(m ChatModel) bool { return m.provider() == provider })
	}
	if got := advice("anthropic"); got != "" {
		t.Errorf("anthropic: %q", got)
	}
	if got := advice("groq"); !strings.Contains(got, "groq/openai/gpt-oss-120b, the best you have now") || !strings.Contains(got, "ANTHROPIC_API_KEY") {
		t.Errorf("groq: %q", got)
	}
	if got := advice("ollama"); !strings.Contains(got, "None of your models is tested at planning") {
		t.Errorf("ollama: %q", got)
	}
}

func TestThinkingIsSentOnlyToModelsThatTakeIt(t *testing.T) {
	catalog := &Catalog{Chat: []ChatModel{
		{Model: "alpha/thinks", Tier: TierStandard, ContextWindow: 100_000, Thinking: []string{"low", "high"}},
		{Model: "alpha/plain", Tier: TierStandard, ContextWindow: 100_000},
	}}
	router := NewRouter(providers(&fake{name: "alpha"}), catalog, nil, slog.New(slog.DiscardHandler))
	s := NewService(router, nil, 0, slog.New(slog.DiscardHandler))
	for model, want := range map[string]Thinking{"alpha/thinks": ThinkHigh, "alpha/plain": "", "alpha/unknown": ""} {
		if got := s.request(ChatInput{Thinking: ThinkHigh}, Route{Model: model}).Thinking; got != want {
			t.Errorf("%s: %q", model, got)
		}
	}
	messages := []Message{{Role: RoleUser, Parts: []Part{{Text: "Hi"}}}}
	claude, err := NewAnthropic(ProviderConfig{Name: "anthropic"}, nil).payload(Request{Messages: messages, Thinking: ThinkHigh})
	if err != nil || claude["output_config"].(map[string]any)["effort"] != "high" {
		t.Errorf("claude = %v, %v", claude["output_config"], err)
	}
	openai := NewOpenAI(ProviderConfig{Name: "groq"}, nil, "max_tokens")
	if got := openai.payload(Request{Messages: messages, Thinking: ThinkHigh})["reasoning_effort"]; got != "high" {
		t.Errorf("openai = %v", got)
	}
	if _, set := openai.payload(Request{Messages: messages})["reasoning_effort"]; set {
		t.Error("the model's own default must stay when no level is asked for")
	}
}
