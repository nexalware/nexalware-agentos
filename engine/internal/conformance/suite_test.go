package conformance

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"testing"
	"testing/fstest"
)

// TestMain lets the test binary act as the Go reference runner when the suite starts it.
func TestMain(m *testing.M) {
	if mode, ok := os.LookupEnv(runnerModeEnv); ok {
		if err := runGoRunner(mode); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// suite runs the built-in scenarios whose names contain run, with the reference runner
// telling the given lies.
func suite(t *testing.T, lies, run string) ([]Result, string, error) {
	t.Setenv(runnerModeEnv, lies)
	var out bytes.Buffer
	results, err := Run(Options{Runner: []string{os.Args[0]}, Run: run, Verbose: true, Out: &out})
	return results, out.String(), err
}

func TestReferenceRunnerPassesEveryScenario(t *testing.T) {
	results, out, err := suite(t, "", "")
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, r := range results {
		if r.Status != Pass {
			t.Errorf("%s: %s %v", r.Name, r.Status, r.Problems)
		}
	}
}

func TestSuiteCatchesSDKMistakes(t *testing.T) {
	cases := map[string]string{
		"empty-fallback": "chat/empty-fallback-list-turns-fallback-off",
		"no-cancel":      "stream/cancel-stops-the-provider",
	}
	for lie, scenario := range cases {
		t.Run(lie, func(t *testing.T) {
			results, out, err := suite(t, lie, scenario)
			if err == nil {
				t.Fatalf("the suite passed a runner that lies (%s)\n%s", lie, out)
			}
			if len(results) != 1 || results[0].Status != Fail {
				t.Errorf("want %s to fail\n%s", scenario, out)
			}
		})
	}
}

func TestUnsupportedActionsAreSkipped(t *testing.T) {
	t.Setenv(runnerModeEnv, "")
	files := fstest.MapFS{"x.json": {Data: []byte(`[
		{"name": "a/chat", "steps": [{"action": "chat", "params": {"model": "fake/echo", "messages": [{"role": "user", "text": "hi"}]}, "expect": {"result": {"text": "hi"}}}]},
		{"name": "a/teleport", "steps": [{"action": "teleport"}]}
	]`)}}
	results, err := Run(Options{Runner: []string{os.Args[0]}, Scenarios: files})
	if err != nil {
		t.Fatal(err)
	}
	got := []Status{results[0].Status, results[1].Status}
	if !slices.Equal(got, []Status{Pass, Skip}) {
		t.Errorf("statuses %v, want PASS then SKIP", got)
	}
}

func TestBadScenarioFilesAreRefused(t *testing.T) {
	cases := map[string]string{
		"unknown field": `[{"name": "a", "stepz": []}]`,
		"no steps":      `[{"name": "a", "steps": []}]`,
		"duplicate":     `[{"name": "a", "steps": [{"action": "chat"}]}, {"name": "a", "steps": [{"action": "chat"}]}]`,
	}
	for name, data := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Run(Options{Runner: []string{"true"}, Scenarios: fstest.MapFS{"x.json": {Data: []byte(data)}}})
			if err == nil {
				t.Error("want an error")
			}
		})
	}
}

func TestMatch(t *testing.T) {
	cases := []struct {
		name             string
		expected, actual any
		ok               bool
	}{
		{"subset object", map[string]any{"a": 1.0}, map[string]any{"a": 1.0, "b": 2.0}, true},
		{"wrong value", map[string]any{"a": 1.0}, map[string]any{"a": 2.0}, false},
		{"null means missing", map[string]any{"a": nil}, map[string]any{}, true},
		{"null rejects a value", map[string]any{"a": nil}, map[string]any{"a": "x"}, false},
		{"list length", []any{1.0}, []any{1.0, 2.0}, false},
		{"nonempty", "$nonempty", "x", true},
		{"nonempty empty", "$nonempty", "", false},
		{"contains", map[string]any{"$contains": "up"}, "upgrade now", true},
		{"contains missing", map[string]any{"$contains": "up"}, "down", false},
		{"includes", map[string]any{"$includes": []any{map[string]any{"m": "b"}}}, []any{map[string]any{"m": "a"}, map[string]any{"m": "b"}}, true},
		{"includes missing", map[string]any{"$includes": []any{map[string]any{"m": "c"}}}, []any{map[string]any{"m": "a"}}, false},
		{"empty list vs null", []any{}, nil, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			problems := match(c.expected, c.actual, "x")
			if (len(problems) == 0) != c.ok {
				t.Errorf("match = %v, want ok=%v", problems, c.ok)
			}
		})
	}
}
