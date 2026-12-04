package oauth

import "testing"

func TestAServerNamesOnlyItsOwnSiteAsItsResource(t *testing.T) {
	for named, want := range map[string]bool{
		"https://mcp.slack.com":          true,
		"https://mcp.slack.com/":         true,
		"https://mcp.slack.com/mcp":      true,
		"https://mcp.slack.com/m":        false,
		"https://slack.com":              false,
		"http://mcp.slack.com":           false,
		"https://mcp.slack.com.evil.com": false,
	} {
		if got := covers(named, "https://mcp.slack.com/mcp"); got != want {
			t.Errorf("covers(%q) = %v", named, got)
		}
	}
}
