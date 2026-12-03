package agents

import (
	"fmt"
	"strings"

	"github.com/nexalware/agentos/engine/internal/modules/models"
)

// advice tells the developer in plain words when an agent's model cannot lead helpers, or "" when it can.
func advice(s spec, router *models.Router) string {
	if s.helpers == 0 || s.model == models.AgentAlias || leads(s.model, router) {
		return ""
	}
	prefix, rest, _ := strings.Cut(s.model, "/")
	if prefix == models.AliasProvider {
		return adviceText("The "+s.model+" models are", models.Tier(rest) == models.TierSmall)
	}
	m, known := router.Catalog().Lookup(s.model)
	return adviceText(s.model+" is", known && m.Tier == models.TierSmall)
}

// leads reports whether a model, a tier or nexalware/agent can lead helpers: a usable model behind it
// passed the live tests for the helpers feature.
func leads(model string, router *models.Router) bool {
	catalog := router.Catalog()
	prefix, rest, _ := strings.Cut(model, "/")
	if prefix == models.AliasProvider {
		for _, m := range catalog.Chat {
			if (model == models.AgentAlias || m.Tier == models.Tier(rest)) && router.Usable(m) && m.Has(models.FeatureHelpers) {
				return true
			}
		}
		return false
	}
	m, known := catalog.Lookup(model)
	return known && m.Has(models.FeatureHelpers)
}

// adviceText words the advice for a model that is small or simply untested at leading helpers.
func adviceText(subject string, small bool) string {
	why := "not yet tested at splitting big tasks among helpers"
	if small {
		why = "fast and cheap but not reliable at splitting big tasks"
	}
	return fmt.Sprintf("%s %s, so this agent will do all the work itself. "+
		"For better results on big tasks, use the default model (%s), or turn helpers off to hide this message.",
		subject, why, models.AgentAlias)
}
