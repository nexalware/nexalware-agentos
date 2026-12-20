package models

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

// AliasProvider is the reserved prefix of tier aliases such as "nexalware/standard".
const AliasProvider = "nexalware"

// LeadAlias picks the strongest model that leads crew agents well, best first, for planning and leading.
const LeadAlias = AliasProvider + "/lead"

// AgentAlias picks models that call tools and lead crew agents well; it is the default model of agents.
const AgentAlias = AliasProvider + "/agent"

//go:embed catalog.toml
var builtinCatalog []byte

var modelNamePattern = regexp.MustCompile(`^[a-z0-9-]{1,32}/[A-Za-z0-9._:/-]{1,128}$`)

// Tier is a model quality level.
type Tier string

// Tiers, best first; a premium model is used only when it is named, never chosen by the engine.
const (
	TierPremium  Tier = "premium"
	TierFrontier Tier = "frontier"
	TierStandard Tier = "standard"
	TierSmall    Tier = "small"
)

// rank orders tiers: higher is better, 0 for an unknown tier.
func (t Tier) rank() int {
	switch t {
	case TierPremium:
		return 4
	case TierFrontier:
		return 3
	case TierStandard:
		return 2
	case TierSmall:
		return 1
	}
	return 0
}

// Rank orders tiers: higher is better, 0 for an unknown tier.
func (t Tier) Rank() int {
	return t.rank()
}

// Thinking is how hard a model thinks before it answers; empty leaves the model's own default.
type Thinking string

// ThinkHigh is used for planning, leading, recovering from failures and risky work.
const ThinkHigh Thinking = "high"

// ChatModel is a chat model the engine may pick on its own.
//
// Fields:
//
//	Thinking: The thinking levels the provider accepts for it; empty when it cannot be set.
type ChatModel struct {
	Model           string   `toml:"model"`
	Tier            Tier     `toml:"tier"`
	ContextWindow   int64    `toml:"context_window"`
	Inputs          []string `toml:"inputs"`
	MinImageSide    int      `toml:"min_image_side"`
	MaxOutputTokens int64    `toml:"max_output_tokens"`
	StopSequences   *bool    `toml:"stop_sequences"`
	Features        []string `toml:"features"`
	Price           *Price   `toml:"price"`
	Thinking        []string `toml:"thinking"`
}

// Model features, each set only after live tests.
const (
	FeatureTools         = "tools"
	FeatureCrewAgents    = "crew_agents"
	oldFeatureCrewAgents = "helpers"
	FeatureWebSearch     = "web_search"
	FeatureCommands      = "commands"
)

// CommandTool is the built-in tool that runs commands; requests offering it prefer models that passed the commands test.
const CommandTool = "run_command"

// Price is a model's price in USD per million tokens.
//
// Fields:
//
//	CacheRead, CacheWrite: Unset means the input price.
//	LongPromptOver, Long: Prices that apply instead when a prompt has more input tokens than this.
//	WebSearch: USD per 1,000 searches the model makes with its own web search.
type Price struct {
	Input          float64  `toml:"input"`
	Output         float64  `toml:"output"`
	CacheRead      *float64 `toml:"cache_read"`
	CacheWrite     *float64 `toml:"cache_write"`
	LongPromptOver int64    `toml:"long_prompt_over"`
	Long           *Price   `toml:"long"`
	WebSearch      float64  `toml:"web_search"`
}

// Cost returns the USD cost of one call's usage.
func (p Price) Cost(u Usage) float64 {
	if p.Long != nil && p.LongPromptOver > 0 && u.InputTokens > p.LongPromptOver {
		long := *p.Long
		long.WebSearch = p.WebSearch
		return long.Cost(u)
	}
	uncached := max(u.InputTokens-u.CacheReadTokens-u.CacheWriteTokens, 0)
	cost := float64(uncached)*p.Input + float64(u.OutputTokens)*p.Output +
		float64(u.CacheReadTokens)*orPrice(p.CacheRead, p.Input) + float64(u.CacheWriteTokens)*orPrice(p.CacheWrite, p.Input)
	return cost/1_000_000 + float64(u.WebSearches)*p.WebSearch/1_000
}

// orPrice returns the price if set, else the fallback.
func orPrice(price *float64, fallback float64) float64 {
	if price == nil {
		return fallback
	}
	return *price
}

// valid checks that every price is zero or more.
func (p Price) valid() bool {
	ok := p.Input >= 0 && p.Output >= 0 && orPrice(p.CacheRead, 0) >= 0 && orPrice(p.CacheWrite, 0) >= 0 && p.LongPromptOver >= 0
	if p.Long != nil {
		ok = ok && p.LongPromptOver > 0 && p.Long.Long == nil && p.Long.valid()
	}
	return ok
}

// dearest returns the most a million output tokens can cost.
func (p Price) dearest() float64 {
	if p.Long != nil {
		return max(p.Output, p.Long.Output)
	}
	return p.Output
}

// Has reports whether the model has a tested feature.
func (m ChatModel) Has(feature string) bool {
	return slices.Contains(m.Features, feature)
}

// AcceptsImages reports whether the model reads images.
func (m ChatModel) AcceptsImages() bool {
	return slices.Contains(m.Inputs, "image")
}

// stopSequencesWork reports whether stop sequences behave as callers expect.
func (m ChatModel) stopSequencesWork() bool {
	return m.StopSequences == nil || *m.StopSequences
}

// provider returns the model's provider prefix.
func (m ChatModel) provider() string {
	prefix, _, _ := strings.Cut(m.Model, "/")
	return prefix
}

// abilities returns what every listing of one model must agree on.
func (m ChatModel) abilities() string {
	return fmt.Sprint(m.ContextWindow, m.Inputs, m.MinImageSide, m.MaxOutputTokens, m.stopSequencesWork(), m.Features, m.priceText(), m.Thinking)
}

// priceText renders the price for comparing listings.
func (m ChatModel) priceText() string {
	if m.Price == nil {
		return "none"
	}
	text, _ := json.Marshal(m.Price)
	return string(text)
}

// AudioModel is a speech-to-text or text-to-speech model; only speech models have voices and formats.
type AudioModel struct {
	Model   string   `toml:"model"`
	Voices  []string `toml:"voices"`
	Formats []string `toml:"formats"`
}

// provider returns the model's provider prefix.
func (m AudioModel) provider() string {
	prefix, _, _ := strings.Cut(m.Model, "/")
	return prefix
}

// catalogFile is the shape of a catalog file.
type catalogFile struct {
	Chat          []ChatModel  `toml:"chat"`
	Transcription []AudioModel `toml:"transcription"`
	Speech        []AudioModel `toml:"speech"`
}

// Catalog lists models in preference order; Named holds models without a tier.
type Catalog struct {
	Chat          []ChatModel
	Transcription []AudioModel
	Speech        []AudioModel
	Named         []ChatModel
}

// BuiltinCatalog returns the catalog shipped with the engine.
func BuiltinCatalog() (*Catalog, error) {
	return LoadCatalog(builtinCatalog)
}

// LoadCatalog parses and validates a catalog file.
func LoadCatalog(data []byte) (*Catalog, error) {
	var file catalogFile
	decoder := toml.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&file); err != nil {
		return nil, fmt.Errorf("model catalog is invalid: %w", err)
	}
	home := map[string]ChatModel{}
	listed := map[string]bool{}
	for i := range file.Chat {
		m := &file.Chat[i]
		if len(m.Inputs) == 0 {
			m.Inputs = []string{"text"}
		}
		if m.MinImageSide == 0 {
			m.MinImageSide = 1
		}
		m.Features = renameFeatures(m.Features)
		if err := validateChatModel(*m); err != nil {
			return nil, err
		}
		key := m.Model + "@" + string(m.Tier)
		if listed[key] {
			return nil, fmt.Errorf("model catalog lists %s twice in tier %s", m.Model, m.Tier)
		}
		listed[key] = true
		if first, ok := home[m.Model]; ok && first.abilities() != m.abilities() {
			return nil, fmt.Errorf("model catalog gives %s different abilities in different tiers", m.Model)
		}
		if _, ok := home[m.Model]; !ok {
			home[m.Model] = *m
		}
	}
	if err := validateAudioModels(file.Transcription, false); err != nil {
		return nil, err
	}
	if err := validateAudioModels(file.Speech, true); err != nil {
		return nil, err
	}
	return &Catalog{Chat: file.Chat, Transcription: file.Transcription, Speech: file.Speech}, nil
}

// validateAudioModels checks transcription or speech entries.
func validateAudioModels(entries []AudioModel, speech bool) error {
	listed := map[string]bool{}
	for _, m := range entries {
		switch {
		case !modelNamePattern.MatchString(m.Model):
			return fmt.Errorf("model catalog entry %q is not a <provider>/<model> name", m.Model)
		case m.provider() == AliasProvider:
			return fmt.Errorf("model catalog entry %q uses the reserved prefix %q", m.Model, AliasProvider)
		case listed[m.Model]:
			return fmt.Errorf("model catalog lists %s twice", m.Model)
		case !speech && (len(m.Voices) > 0 || len(m.Formats) > 0):
			return fmt.Errorf("transcription model %q must not list voices or formats", m.Model)
		case speech && (len(m.Voices) == 0 || len(m.Formats) == 0):
			return fmt.Errorf("speech model %q needs at least one voice and one format", m.Model)
		}
		listed[m.Model] = true
		for _, voice := range m.Voices {
			if !voicePattern.MatchString(voice) {
				return fmt.Errorf("speech model %q has invalid voice %q", m.Model, voice)
			}
		}
		for _, format := range m.Formats {
			if !slices.Contains(SpeechFormats, format) {
				return fmt.Errorf("speech model %q has unknown format %q", m.Model, format)
			}
		}
	}
	return nil
}

// speechModel finds a speech model by name.
func (c *Catalog) speechModel(name string) (AudioModel, bool) {
	for _, m := range c.Speech {
		if m.Model == name {
			return m, true
		}
	}
	return AudioModel{}, false
}

// renameFeatures reads features saved under an older name, so files written before a rename work.
func renameFeatures(features []string) []string {
	for i, f := range features {
		if f == oldFeatureCrewAgents {
			features[i] = FeatureCrewAgents
		}
	}
	return features
}

// validateChatModel checks one entry's fields.
func validateChatModel(m ChatModel) error {
	switch {
	case !modelNamePattern.MatchString(m.Model):
		return fmt.Errorf("model catalog entry %q is not a <provider>/<model> name", m.Model)
	case m.provider() == AliasProvider:
		return fmt.Errorf("model catalog entry %q uses the reserved prefix %q", m.Model, AliasProvider)
	case m.Tier.rank() == 0:
		return fmt.Errorf("model catalog entry %q has unknown tier %q", m.Model, m.Tier)
	case m.ContextWindow < 1:
		return fmt.Errorf("model catalog entry %q needs a positive context_window", m.Model)
	case m.MinImageSide < 1 || m.MaxOutputTokens < 0:
		return fmt.Errorf("model catalog entry %q has a negative limit", m.Model)
	}
	for _, input := range m.Inputs {
		if input != "text" && input != "image" {
			return fmt.Errorf("model catalog entry %q has unknown input %q", m.Model, input)
		}
	}
	for _, feature := range m.Features {
		if !slices.Contains([]string{FeatureTools, FeatureCrewAgents, FeatureWebSearch, FeatureCommands}, feature) {
			return fmt.Errorf("model catalog entry %q has unknown feature %q", m.Model, feature)
		}
	}
	for _, level := range m.Thinking {
		if !slices.Contains([]string{"low", "medium", "high"}, level) {
			return fmt.Errorf("model catalog entry %q has unknown thinking level %q; use low, medium or high", m.Model, level)
		}
	}
	if m.Has(FeatureCrewAgents) && !m.Has(FeatureTools) {
		return fmt.Errorf("model catalog entry %q has crew agents without tools", m.Model)
	}
	if m.Has(FeatureCommands) && !m.Has(FeatureTools) {
		return fmt.Errorf("model catalog entry %q has commands without tools", m.Model)
	}
	if m.Price != nil && !m.Price.valid() {
		return fmt.Errorf("model catalog entry %q has an invalid price", m.Model)
	}
	return nil
}

// WithOwner returns the catalog with the owner's models from nexalware.toml: each replaces the
// built-in entries of the same model and joins the end of its tier, and unavailable models are
// left out everywhere.
func (c *Catalog) WithOwner(chat []ChatModel, unavailable []Unavailable) (*Catalog, error) {
	if len(chat) == 0 && len(unavailable) == 0 {
		return c, nil
	}
	skip := map[string]bool{}
	for _, u := range unavailable {
		if !modelNamePattern.MatchString(u.Model) {
			return nil, fmt.Errorf("models.unavailable: %q is not a <provider>/<model> name", u.Model)
		}
		skip[u.Model] = true
	}
	owned := map[string]bool{}
	listed := map[string]bool{}
	for i := range chat {
		m := &chat[i]
		if len(m.Inputs) == 0 {
			m.Inputs = []string{"text"}
		}
		if m.MinImageSide == 0 {
			m.MinImageSide = 1
		}
		m.Features = renameFeatures(m.Features)
		if err := validateChatModel(*m); err != nil {
			return nil, fmt.Errorf("models.chat: %w", err)
		}
		key := m.Model + "@" + string(m.Tier)
		if listed[key] {
			return nil, fmt.Errorf("models.chat lists %s twice in tier %s", m.Model, m.Tier)
		}
		listed[key] = true
		owned[m.Model] = true
	}
	merged := &Catalog{Transcription: c.Transcription, Speech: c.Speech, Named: c.Named}
	for _, m := range c.Chat {
		if !owned[m.Model] && !skip[m.Model] {
			merged.Chat = append(merged.Chat, m)
		}
	}
	for _, m := range chat {
		if !skip[m.Model] {
			merged.Chat = append(merged.Chat, m)
		}
	}
	return merged, nil
}

// Lookup finds a model by name, returning its home-tier listing.
func (c *Catalog) Lookup(name string) (ChatModel, bool) {
	for _, m := range c.Chat {
		if m.Model == name {
			return m, true
		}
	}
	return ChatModel{}, false
}
