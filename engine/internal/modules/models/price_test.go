package models

import (
	"math"
	"strings"
	"testing"
)

func near(a, b float64) bool {
	return math.Abs(a-b) < 1e-9
}

func TestPriceCost(t *testing.T) {
	cacheRead, cacheWrite := 0.20, 5.0
	opus := Price{Input: 4, Output: 20, CacheRead: &cacheRead, CacheWrite: &cacheWrite}
	usage := Usage{InputTokens: 1_000_000, OutputTokens: 100_000, CacheReadTokens: 500_000, CacheWriteTokens: 100_000}

	if got := opus.Cost(usage); !near(got, 400_000*4e-6+100_000*20e-6+500_000*0.2e-6+100_000*5e-6) {
		t.Fatalf("opus cost = %v", got)
	}
	if got := (Price{Input: 0.8, Output: 4}).Cost(usage); !near(got, 1_000_000*0.8e-6+100_000*4e-6) {
		t.Fatalf("cache priced at input = %v", got)
	}
	long := Price{Input: 0.10, Output: 0.50, LongPromptOver: 100_000, Long: &Price{Input: 0.50, Output: 2.50}}
	if got := long.Cost(Usage{InputTokens: 100_000, OutputTokens: 1000}); !near(got, 100_000*0.1e-6+1000*0.5e-6) {
		t.Fatalf("short prompt = %v", got)
	}
	if got := long.Cost(Usage{InputTokens: 100_001, OutputTokens: 1000}); !near(got, 100_001*0.5e-6+1000*2.5e-6) {
		t.Fatalf("long prompt = %v", got)
	}
}

func TestBuiltinCatalogHasTestedFeaturesAndPrices(t *testing.T) {
	c, err := BuiltinCatalog()
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range c.Chat {
		if m.Price == nil {
			t.Errorf("%s has no price", m.Model)
		}
		if !strings.HasPrefix(m.Model, "ollama/") && !m.Has(FeatureTools) {
			t.Errorf("%s passed the live tool tests but is not marked tools", m.Model)
		}
	}
}

func TestCatalogRefusesBadFeaturesAndPrices(t *testing.T) {
	entry := "[[chat]]\nmodel = \"x/m\"\ntier = \"small\"\ncontext_window = 10\n"
	for name, extra := range map[string]string{
		"unknown feature":           `features = ["telepathy"]`,
		"crew agents without tools": `features = ["crew_agents"]`,
		"negative price":            `price = { input = -1, output = 1 }`,
		"long without limit":        `price = { input = 1, output = 1, long = { input = 2, output = 2 } }`,
		"unknown price field":       `price = { input = 1, output = 1, per_image = 2 }`,
	} {
		if _, err := LoadCatalog([]byte(entry + extra + "\n")); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	twice := entry + "price = { input = 1, output = 1 }\n" + strings.Replace(entry, "small", "standard", 1) + "price = { input = 2, output = 1 }\n"
	if _, err := LoadCatalog([]byte(twice)); err == nil {
		t.Error("different prices in two tiers were accepted")
	}
}
