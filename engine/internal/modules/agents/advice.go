package agents

import (
	"fmt"
	"strings"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

// advice tells the developer in plain words when an agent's model cannot lead crew agents or may make
// mistakes with commands, or "" when it is fine for both.
func advice(s spec, router *models.Router) string {
	return strings.TrimSpace(crewAgentsAdvice(s, router) + " " + commandsAdvice(s, router))
}

// crewAgentsAdvice tells the developer when an agent's model cannot lead crew agents, or "" when it can.
func crewAgentsAdvice(s spec, router *models.Router) string {
	if s.crewAgents == 0 || s.model == models.AgentAlias || leads(s.model, router) {
		return ""
	}
	prefix, rest, _ := strings.Cut(s.model, "/")
	if prefix == models.AliasProvider {
		return adviceText("The "+s.model+" models are", models.Tier(rest) == models.TierSmall)
	}
	m, known := router.Catalog().Lookup(s.model)
	return adviceText(s.model+" is", known && m.Tier == models.TierSmall)
}

// commandsAdvice warns, for an agent that can run commands, when its model has not passed the
// commands test of models check; the run still goes ahead with it.
func commandsAdvice(s spec, router *models.Router) string {
	if _, runs := s.tools[models.CommandTool]; !runs || has(s.model, router, models.FeatureCommands) {
		return ""
	}
	test := "Run nexalware agentos models check to test your models."
	switch prefix, _, _ := strings.Cut(s.model, "/"); {
	case s.model == models.AgentAlias:
		return "None of your models has passed the commands test yet, so this agent may make mistakes running commands. " + test
	case prefix == models.AliasProvider:
		return fmt.Sprintf("None of the %s models has passed the commands test, so this agent may make mistakes running commands. "+
			"%s is more reliable for computer tasks.", s.model, models.AgentAlias)
	}
	return fmt.Sprintf("%s has not passed the commands test, so it may make mistakes running commands. "+
		"%s is more reliable for computer tasks. %s", s.model, models.AgentAlias, test)
}

// leads reports whether a model, a tier or nexalware/agent can lead crew agents: a usable model behind it
// passed the live tests for the crew agents feature.
func leads(model string, router *models.Router) bool {
	return has(model, router, models.FeatureCrewAgents)
}

// has reports whether a model, a tier or nexalware/agent has a tested feature: for an alias, a usable
// model behind it has it.
func has(model string, router *models.Router, feature string) bool {
	catalog := router.Catalog()
	prefix, rest, _ := strings.Cut(model, "/")
	if prefix == models.AliasProvider {
		for _, m := range catalog.Chat {
			if (model == models.AgentAlias || m.Tier == models.Tier(rest)) && router.Pickable(m) && m.Has(feature) {
				return true
			}
		}
		return false
	}
	m, known := catalog.Lookup(model)
	return known && m.Has(feature)
}

// adviceText words the advice for a model that is small or simply untested at leading crew agents.
func adviceText(subject string, small bool) string {
	why := "not yet tested at splitting big tasks among crew agents"
	if small {
		why = "fast and cheap but not reliable at splitting big tasks"
	}
	return fmt.Sprintf("%s %s, so this agent will do all the work itself. "+
		"For better results on big tasks, use the default model (%s), or turn crew agents off to hide this message.",
		subject, why, models.AgentAlias)
}
