package agents

import (
	"encoding/json"
	"slices"
	"strings"
)

// manyPeople is how many people a message goes to before it always needs its own approval.
const manyPeople = 10

// recipientNames are the arguments that hold who a service's message goes to.
var recipientNames = []string{"to", "cc", "bcc", "recipient", "recipients", "email", "emails", "email_addresses", "phone_numbers",
	"users", "user_ids", "customers", "members", "audience"}

// people counts who a call writes to, from its longest list of recipients; 0 when it writes to nobody.
func (t tool) people(arguments string) int {
	messages := slices.Contains(t.effects, "messages")
	if !messages && t.server == "" {
		return 0
	}
	var values map[string]any
	if json.Unmarshal([]byte(arguments), &values) != nil {
		return 0
	}
	most := 0
	for name, value := range values {
		if !messages && !slices.Contains(recipientNames, strings.ToLower(strings.ReplaceAll(words(name), " ", "_"))) {
			continue
		}
		switch v := value.(type) {
		case []any:
			most = max(most, len(v))
		case string:
			if n := strings.Count(v, "@"); n > 1 {
				most = max(most, n)
			}
		}
	}
	return most
}
