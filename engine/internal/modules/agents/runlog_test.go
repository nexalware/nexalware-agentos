package agents

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

// ends returns the "agent run ended" lines of a JSON log, by kind.
func ends(t *testing.T, logs *bytes.Buffer) map[string][]map[string]any {
	t.Helper()
	found := map[string][]map[string]any{}
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		var record map[string]any
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			t.Fatalf("not JSON: %s", line)
		}
		if record["msg"] == "agent run ended" {
			kind, _ := record["kind"].(string)
			found[kind] = append(found[kind], record)
		}
	}
	return found
}

func TestEachRunEndsWithOneLineAndTheTopLineHoldsTheTree(t *testing.T) {
	replies := byAgent(map[string]reply{
		"You write.":    callThenSay("researcher", task, "Brief: Lagos is hot today."),
		"You research.": callThenSay("weather", `{"city":"Lagos"}`, "Lagos is 31C."),
	})
	h := newHarness(t, replies, replies)
	var logs bytes.Buffer
	h.module.log.Store(slog.New(slog.NewJSONHandler(&logs, nil)))
	out := drive(start(t, t.Context(), h, writer(researcher()), "Write a weather brief."), map[string]toolFunc{"weather": weather})
	if out.err != nil {
		t.Fatal(out.err)
	}
	if strings.Contains(logs.String(), "Lagos") || strings.Contains(logs.String(), "weather brief") {
		t.Errorf("the log holds message content or tool arguments:\n%s", logs.String())
	}
	found := ends(t, &logs)
	if len(found[kindAgent]) != 1 || len(found[kindTool]) != 1 {
		t.Fatalf("lines by kind: %v", found)
	}
	top := found[kindAgent][0]
	if top["run"] != out.completed.GetRunId() || top["outcome"] != "ok" || top["steps"] != 2.0 || top["tool_calls"] != 1.0 ||
		top["input_tokens"] != 4000.0 || top["runs_started"] != 1.0 || top["model"] == "" {
		t.Errorf("top line = %v", top)
	}
	if _, ok := top["duration_ms"]; !ok {
		t.Error("the top line has no duration")
	}
	if tools, _ := top["tools"].(map[string]any); tools["researcher"] != 1.0 {
		t.Errorf("tools = %v", top["tools"])
	}
	team, _ := top["team"].([]any)
	if len(team) != 1 {
		t.Fatalf("team = %v", top["team"])
	}
	child := team[0].(map[string]any)
	if child["agent"] != "researcher" || child["kind"] != kindTool || child["outcome"] != "ok" ||
		child["tools"].(map[string]any)["weather"] != 1.0 {
		t.Errorf("child = %v", child)
	}
	if line := found[kindTool][0]; line["parent_run"] != out.completed.GetRunId() || line["input_tokens"] != 2000.0 {
		t.Errorf("child line = %v", line)
	}
}

func TestAFailedRunSaysWhyWithACode(t *testing.T) {
	down := func(models.Request) (models.Completion, error) {
		return models.Completion{}, models.Fail(models.CodeUnavailable, "provider down")
	}
	h := newHarness(t, down, down)
	var logs bytes.Buffer
	h.module.log.Store(slog.New(slog.NewJSONHandler(&logs, nil)))
	out := drive(start(t, t.Context(), h, agentSpec("crew_agent"), "Hi"), nil)
	if out.err == nil {
		t.Fatal("the run did not fail")
	}
	found := ends(t, &logs)
	if len(found[kindAgent]) != 1 || found[kindAgent][0]["outcome"] != "failed" || found[kindAgent][0]["reason"] != "upstream_unavailable" {
		t.Errorf("lines = %v", found)
	}
}
