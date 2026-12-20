package models

import (
	"cmp"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
)

const (
	charsPerToken        = 3
	imageTokens          = 1_600
	outputAllowanceToken = 1_024
	defaultMostOutput    = 25.0
)

// Needs is what a model must handle to take a request.
type Needs struct {
	Images            bool
	Tokens            int64
	SmallestImageSide int
	MaxTokens         int
	UsesStop          bool
	Tools             bool
	Priced            bool
	WebSearch         bool
	Commands          bool
}

// NeedsOf estimates a request's needs.
func NeedsOf(messages []Message, maxTokens *int, stop []string) Needs {
	needs := Needs{UsesStop: len(stop) > 0}
	var chars, images int64
	for _, m := range messages {
		for _, c := range m.ToolCalls {
			chars += int64(len(c.Name) + len(c.Arguments))
		}
		for _, p := range m.Parts {
			if p.Image == nil {
				chars += int64(len(p.Text))
				continue
			}
			images++
			if side := min(p.Image.Width, p.Image.Height); side > 0 &&
				(needs.SmallestImageSide == 0 || side < needs.SmallestImageSide) {
				needs.SmallestImageSide = side
			}
		}
	}
	output := int64(outputAllowanceToken)
	if maxTokens != nil {
		needs.MaxTokens = *maxTokens
		output = int64(*maxTokens)
	}
	needs.Images = images > 0
	needs.Tokens = chars/charsPerToken + images*imageTokens + output
	return needs
}

// unmetBy says why a model cannot take the request, or "" when it can.
func (n Needs) unmetBy(m ChatModel) string {
	switch {
	case n.Images && !m.AcceptsImages():
		return "no_image_input"
	case n.Images && n.SmallestImageSide > 0 && n.SmallestImageSide < m.MinImageSide:
		return "image_too_small"
	case n.UsesStop && !m.stopSequencesWork():
		return "no_stop_sequences"
	case n.MaxTokens > 0 && m.MaxOutputTokens > 0 && int64(n.MaxTokens) > m.MaxOutputTokens:
		return "output_too_long"
	case n.Tokens > m.ContextWindow:
		return "context_too_small"
	case n.Tools && !m.Has(FeatureTools):
		return "no_tools"
	case n.WebSearch && !m.Has(FeatureWebSearch):
		return "no_web_search"
	case n.Priced && m.Price == nil:
		return "no_price"
	}
	return ""
}

// Route is one candidate in a fallback chain.
type Route struct {
	Model      string
	Provider   Provider
	Native     string
	Downgraded bool
}

// Router builds the ordered list of models to try.
type Router struct {
	providers        map[string]Provider
	catalog          *Catalog
	defaultFallbacks []string
	voices           map[string][]VoiceChoice
	mostOutput       float64
	log              *slog.Logger
}

// WithVoices sets the voices the owner named in nexalware.toml and returns the router.
func (r *Router) WithVoices(voices map[string][]VoiceChoice) *Router {
	r.voices = voices
	return r
}

// WithMostPerMillionOutput sets the dearest output, in USD per million tokens, of a model the engine
// may choose by itself, and returns the router.
func (r *Router) WithMostPerMillionOutput(usd float64) *Router {
	r.mostOutput = usd
	return r
}

// NamedVoices returns the voices the owner named in nexalware.toml.
func (r *Router) NamedVoices() map[string][]VoiceChoice {
	return r.voices
}

// NewRouter creates a router over the configured providers.
func NewRouter(providers []Provider, catalog *Catalog, defaultFallbacks []string, log *slog.Logger) *Router {
	byName := make(map[string]Provider, len(providers))
	for _, p := range providers {
		byName[p.Name()] = p
	}
	return &Router{providers: byName, catalog: catalog, defaultFallbacks: defaultFallbacks, mostOutput: defaultMostOutput, log: log}
}

// Catalog returns the router's catalog.
func (r *Router) Catalog() *Catalog {
	return r.catalog
}

// ProviderNames lists the configured providers, sorted.
func (r *Router) ProviderNames() []string {
	names := make([]string, 0, len(r.providers))
	for name := range r.providers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

// Usable reports whether a catalog model's provider is configured.
func (r *Router) Usable(m ChatModel) bool {
	_, ok := r.providers[m.provider()]
	return ok
}

// Pickable reports whether the engine may choose a model by itself: its provider is configured, and
// it is neither premium nor dearer than the owner allows. Named models are never held to this.
func (r *Router) Pickable(m ChatModel) bool {
	return r.Usable(m) && m.affordable(r.mostOutput)
}

// affordable reports whether a model may be chosen without being named, for the dearest output allowed.
func (m ChatModel) affordable(mostOutput float64) bool {
	return m.Tier != TierPremium && (m.Price == nil || m.Price.dearest() <= mostOutput)
}

// PlanningAdvice tells the developer when none of the models the engine may choose is among the
// strongest at planning, or "" when one is.
func PlanningAdvice(c *Catalog, mostOutput float64, usable func(ChatModel) bool) string {
	best := ChatModel{}
	for _, m := range c.Chat {
		if m.Has(FeatureCrewAgents) && usable(m) && m.affordable(mostOutput) && m.Tier.rank() > best.Tier.rank() {
			best = m
		}
	}
	const add = " For better results on requests with several tasks, add a key for a stronger one, such as ANTHROPIC_API_KEY in .env."
	switch {
	case best.Tier == TierFrontier:
		return ""
	case best.Model == "":
		return "None of your models is tested at planning and leading crew agents, so agents do big requests alone." + add
	}
	return "Plans and crew agents work best with a stronger model than " + best.Model + ", the best you have now." + add
}

// PlanningAdvice is the advice for the models in force.
func (r *Router) PlanningAdvice() string {
	return PlanningAdvice(r.catalog, r.mostOutput, r.Usable)
}

// candidate is a model name with whether it is a lower tier than requested and, for catalog picks, its tier.
type candidate struct {
	model      string
	downgraded bool
	tier       Tier
}

// Plan lists the routes to try, best first; nil fallbacks uses the defaults, empty turns fallback off.
func (r *Router) Plan(model string, needs Needs, fallbacks []string, allowDowngrade bool) ([]Route, error) {
	prefix, rest, _ := strings.Cut(model, "/")
	var chosen []candidate
	var requested ChatModel
	var known bool
	rank := 0
	if model == AgentAlias || model == LeadAlias {
		chosen = append(r.forAgents(model, needs), r.explicit(fallbacks, 0, needs)...)
	} else if prefix == AliasProvider {
		tier := Tier(rest)
		if tier == TierPremium {
			return nil, modelNotFound("premium models are used only by name; write the model itself, such as anthropic/claude-fable-5-2")
		}
		if tier.rank() == 0 {
			return nil, modelNotFound("unknown alias %q; use nexalware/agent, nexalware/frontier, nexalware/standard or nexalware/small", model)
		}
		rank = tier.rank()
		chosen = append(r.fromCatalog(rank, needs, allowDowngrade), r.explicit(fallbacks, rank, needs)...)
	} else {
		requested, known = r.catalog.Lookup(model)
		if known {
			if err := requestedCanTake(model, requested, needs); err != nil {
				return nil, err
			}
			rank = requested.Tier.rank()
		}
		if !known && needs.Priced {
			return nil, invalidRequest("model %q is not in the catalog, so it has no price and max_cost_usd cannot be enforced", model)
		}
		chosen = []candidate{{model: model}}
		switch {
		case fallbacks != nil:
			chosen = append(chosen, r.explicit(fallbacks, rank, needs)...)
		case len(r.defaultFallbacks) > 0:
			chosen = append(chosen, r.explicit(r.defaultFallbacks, rank, needs)...)
		case known:
			chosen = append(chosen, r.fromCatalog(rank, needs, allowDowngrade)...)
		}
	}

	seen := map[string]bool{}
	routes := make([]Route, 0, len(chosen))
	for _, c := range chosen {
		if seen[c.model] {
			continue
		}
		seen[c.model] = true
		route, err := r.route(c)
		if err != nil {
			return nil, err
		}
		routes = append(routes, route)
	}
	if len(routes) == 0 {
		if err := r.tooBigToRead(model, needs, allowDowngrade); err != nil {
			return nil, err
		}
		if dear := r.tooDear(model, needs); dear != "" {
			return nil, modelNotFound("the only model for %q that can take this request is %s, which costs more than the engine may choose by itself ($%g per million output tokens). Name it in your code, or raise most_per_million_output_tokens in nexalware.toml", model, dear, r.mostOutput)
		}
		return nil, modelNotFound("no configured model for %q can take this request", model)
	}
	if len(routes) == 1 {
		r.log.Warn("no fallback available for this request", "model", model,
			"reason", r.whyAlone(model, known, requested, needs, fallbacks))
	}
	return routes, nil
}

// tooDear returns a model that could take the request if it did not cost more than the engine may choose.
func (r *Router) tooDear(model string, needs Needs) string {
	_, rest, _ := strings.Cut(model, "/")
	for _, m := range r.catalog.Chat {
		fits := model == AgentAlias || model == LeadAlias || m.Tier == Tier(rest)
		if fits && m.Tier != TierPremium && r.Usable(m) && !r.Pickable(m) && needs.unmetBy(m) == "" {
			return m.Model
		}
	}
	return ""
}

// TooBigToReadForPerson tells the person a request is more than any model of the app reads at once.
const TooBigToReadForPerson = "This is more than I can read at once, so I had to stop. Please ask about a smaller part, " +
	"or start a new conversation."

// tooBigToRead explains a request refused only for its size; nil when size is not the reason.
func (r *Router) tooBigToRead(model string, needs Needs, allowDowngrade bool) error {
	sizeless := needs
	sizeless.Tokens = 0
	var able []candidate
	if model == AgentAlias || model == LeadAlias {
		able = r.forAgents(model, sizeless)
	} else {
		_, rest, _ := strings.Cut(model, "/")
		able = r.fromCatalog(Tier(rest).rank(), sizeless, allowDowngrade)
	}
	var largest ChatModel
	for _, c := range able {
		if m, ok := r.catalog.Lookup(c.model); ok && m.ContextWindow > largest.ContextWindow {
			largest = m
		}
	}
	if largest.ContextWindow == 0 {
		return nil
	}
	return &Error{Code: CodeInvalidRequest, Message: TooBigToReadForPerson, NeedsTokens: needs.Tokens,
		ReadsAtMost: largest.ContextWindow, ForDeveloper: fmt.Sprintf("the request is about %s tokens, more than any configured "+
			"model for %s can read at once (largest: %s, %s tokens)", Thousands(int(needs.Tokens)), model, largest.Model,
			Thousands(int(largest.ContextWindow)))}
}

// requestedCanTake explains why a model the caller named cannot take the request.
func requestedCanTake(model string, m ChatModel, needs Needs) error {
	switch needs.unmetBy(m) {
	case "no_image_input":
		return invalidRequest("model %q does not accept images", model)
	case "image_too_small":
		return invalidRequest("model %q needs images at least %d pixels wide and high", model, m.MinImageSide)
	case "no_stop_sequences":
		return invalidRequest("model %q cannot use stop sequences reliably; remove stop or choose another model", model)
	case "output_too_long":
		return invalidRequest("model %q can generate at most %d tokens", model, m.MaxOutputTokens)
	case "no_tools":
		return invalidRequest("model %q has not passed the tool tests; use a tier such as nexalware/standard, or a model marked features = [\"tools\"]", model)
	case "no_price":
		return invalidRequest("model %q has no price in the catalog, so max_cost_usd cannot be enforced", model)
	}
	return nil
}

// fromCatalog lists usable catalog models of a tier, then lower tiers when allowed.
func (r *Router) fromCatalog(rank int, needs Needs, allowDowngrade bool) []candidate {
	lowest := rank
	if allowDowngrade {
		lowest = 1
	}
	var chosen []candidate
	for tierRank := rank; tierRank >= lowest; tierRank-- {
		for _, m := range r.catalog.Chat {
			if m.Tier.rank() == tierRank && r.Pickable(m) && needs.unmetBy(m) == "" {
				chosen = append(chosen, candidate{model: m.Model, downgraded: tierRank < rank, tier: m.Tier})
			}
		}
	}
	return r.commandsFirst(chosen, needs)
}

// forAgents lists the models behind nexalware/agent: those that lead crew agents well, then any that call
// tools, each group by tier from standard up to frontier and then small. Behind nexalware/lead the
// strongest tier comes first.
func (r *Router) forAgents(model string, needs Needs) []candidate {
	tiers := []Tier{TierStandard, TierFrontier, TierSmall}
	if model == LeadAlias {
		tiers = []Tier{TierFrontier, TierStandard, TierSmall}
	}
	var chosen []candidate
	for _, crewAgents := range []bool{true, false} {
		for _, tier := range tiers {
			for _, m := range r.catalog.Chat {
				if m.Tier == tier && m.Has(FeatureTools) && m.Has(FeatureCrewAgents) == crewAgents &&
					r.Pickable(m) && needs.unmetBy(m) == "" {
					chosen = append(chosen, candidate{model: m.Model, tier: m.Tier})
				}
			}
		}
	}
	return r.commandsFirst(chosen, needs)
}

// explicit filters a caller's or operator's list.
func (r *Router) explicit(names []string, rank int, needs Needs) []candidate {
	var chosen []candidate
	for _, name := range names {
		m, ok := r.catalog.Lookup(name)
		if !ok && needs.Priced {
			r.log.Info("fallback model cannot take request", "model", name, "reason", "no_price")
			continue
		}
		if !ok {
			chosen = append(chosen, candidate{model: name})
			continue
		}
		if reason := needs.unmetBy(m); reason != "" {
			r.log.Info("fallback model cannot take request", "model", name, "reason", reason)
			continue
		}
		chosen = append(chosen, candidate{model: name, downgraded: rank > 0 && m.Tier.rank() < rank})
	}
	return chosen
}

// route resolves a model name to its provider.
func (r *Router) route(c candidate) (Route, error) {
	prefix, native, ok := strings.Cut(c.model, "/")
	if !ok || prefix == "" || native == "" {
		return Route{}, invalidRequest("model must have the form <provider>/<model>")
	}
	provider, configured := r.providers[prefix]
	if !configured {
		return Route{}, modelNotFound("provider %q is not configured", prefix)
	}
	return Route{Model: c.model, Provider: provider, Native: native, Downgraded: c.downgraded}, nil
}

// whyAlone explains, for operators reading logs, why a request has no fallback.
func (r *Router) whyAlone(model string, known bool, requested ChatModel, needs Needs, fallbacks []string) string {
	prefix, rest, _ := strings.Cut(model, "/")
	if fallbacks != nil && len(fallbacks) == 0 {
		return "the request turned fallback off with an empty fallback list"
	}
	if !known && prefix != AliasProvider {
		return "the model is not in the catalog; add it there or send fallback models"
	}
	if model == AgentAlias || model == LeadAlias {
		return "only one configured model in the catalog calls tools; add a key for another provider"
	}
	tier := Tier(rest)
	if known {
		tier = requested.Tier
	}
	if tier == TierPremium {
		return "it is a premium model, and the engine never chooses another in its place; send fallback models to allow some"
	}
	var blocked []string
	for _, m := range r.catalog.Chat {
		if m.Tier != tier || m.Model == model {
			continue
		}
		if !r.Usable(m) {
			blocked = append(blocked, m.Model+": provider not configured")
		} else if !r.Pickable(m) {
			blocked = append(blocked, m.Model+": costs more than most_per_million_output_tokens")
		} else if reason := needs.unmetBy(m); reason != "" {
			blocked = append(blocked, m.Model+": "+reason)
		}
	}
	if len(blocked) == 0 {
		return fmt.Sprintf("no other %s model is in the catalog", tier)
	}
	return fmt.Sprintf("no other %s model can take it (%s)", tier, strings.Join(blocked, "; "))
}

// commandsFirst moves models that passed the commands test ahead of the others when a request can run
// commands, keeping requested-tier models ahead of downgrades; passing models of the same tier group
// go cheapest first.
func (r *Router) commandsFirst(chosen []candidate, needs Needs) []candidate {
	if !needs.Commands {
		return chosen
	}
	type key struct {
		downgraded, failed bool
		group              int
		price              float64
		at                 int
	}
	keys := make(map[string]key, len(chosen))
	group := 0
	for i, c := range chosen {
		if i > 0 && (c.tier != chosen[i-1].tier || c.downgraded != chosen[i-1].downgraded) {
			group++
		}
		m, _ := r.catalog.Lookup(c.model)
		k := key{downgraded: c.downgraded, failed: !m.Has(FeatureCommands), group: group, price: math.Inf(1), at: i}
		if !k.failed && m.Price != nil {
			k.price = m.Price.Input + m.Price.Output
		}
		if k.failed {
			k.price = 0
		}
		keys[c.model] = k
	}
	out := slices.Clone(chosen)
	slices.SortStableFunc(out, func(a, b candidate) int {
		ka, kb := keys[a.model], keys[b.model]
		switch {
		case ka.downgraded != kb.downgraded:
			return boolOrder(ka.downgraded)
		case ka.failed != kb.failed:
			return boolOrder(ka.failed)
		}
		return cmp.Or(cmp.Compare(ka.group, kb.group), cmp.Compare(ka.price, kb.price), cmp.Compare(ka.at, kb.at))
	})
	return out
}

// boolOrder sorts false before true.
func boolOrder(later bool) int {
	if later {
		return 1
	}
	return -1
}
