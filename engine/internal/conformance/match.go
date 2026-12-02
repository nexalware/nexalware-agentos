package conformance

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
)

// match compares an actual JSON value with an expectation and returns each difference.
// Only fields the expectation lists are compared; see README.md for the special values.
func match(expected, actual any, path string) []string {
	switch want := expected.(type) {
	case string:
		if want == "$nonempty" {
			if empty(actual) {
				return []string{fmt.Sprintf("%s: want a value, got %s", path, show(actual))}
			}
			return nil
		}
	case map[string]any:
		if needle, ok := want["$contains"].(string); ok && len(want) == 1 {
			if s, isString := actual.(string); !isString || !strings.Contains(s, needle) {
				return []string{fmt.Sprintf("%s: want text containing %q, got %s", path, needle, show(actual))}
			}
			return nil
		}
		if items, ok := want["$includes"].([]any); ok && len(want) == 1 {
			return includes(items, actual, path)
		}
		got, ok := actual.(map[string]any)
		if !ok {
			return []string{fmt.Sprintf("%s: want an object, got %s", path, show(actual))}
		}
		var problems []string
		for key, value := range want {
			child, present := got[key]
			if !present && value != nil {
				problems = append(problems, fmt.Sprintf("%s.%s: missing", path, key))
				continue
			}
			problems = append(problems, match(value, child, path+"."+key)...)
		}
		return problems
	case []any:
		got, ok := actual.([]any)
		if !ok || len(got) != len(want) {
			return []string{fmt.Sprintf("%s: want %d items, got %s", path, len(want), show(actual))}
		}
		var problems []string
		for i := range want {
			problems = append(problems, match(want[i], got[i], fmt.Sprintf("%s[%d]", path, i))...)
		}
		return problems
	}
	if !reflect.DeepEqual(expected, actual) {
		return []string{fmt.Sprintf("%s: want %s, got %s", path, show(expected), show(actual))}
	}
	return nil
}

// includes checks that a list has an item matching each expected item.
func includes(items []any, actual any, path string) []string {
	got, ok := actual.([]any)
	if !ok {
		return []string{fmt.Sprintf("%s: want a list, got %s", path, show(actual))}
	}
	var problems []string
	for _, item := range items {
		found := false
		for _, candidate := range got {
			if len(match(item, candidate, path)) == 0 {
				found = true
				break
			}
		}
		if !found {
			problems = append(problems, fmt.Sprintf("%s: no item matches %s", path, show(item)))
		}
	}
	return problems
}

// empty reports whether a value is null, an empty string or an empty list or object.
func empty(v any) bool {
	switch x := v.(type) {
	case nil:
		return true
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}
	return false
}

// show renders a value briefly for messages.
func show(v any) string {
	raw, _ := json.Marshal(v)
	if len(raw) > 300 {
		return string(raw[:300]) + "…"
	}
	return string(raw)
}
