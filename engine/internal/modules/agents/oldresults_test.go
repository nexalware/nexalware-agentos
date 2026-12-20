package agents

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

var oldID = regexp.MustCompile(`read_old_result with id (\d+)`)

func offers(req models.Request, name string) bool {
	return slices.ContainsFunc(req.Tools, func(d models.ToolDef) bool { return d.Name == name })
}

func longReport(string) (string, error) {
	return "Report start. " + strings.Repeat("Lagos was warm. ", 2_500) + "The secret word is mango.", nil
}

func TestALongChatSendsOldResultsShortAndTheAgentCanOpenThem(t *testing.T) {
	for _, off := range []bool{false, true} {
		t.Run(fmt.Sprintf("off=%v", off), func(t *testing.T) {
			h := newHarness(t, callThenSay("weather", `{"city":"Lagos"}`, "Read."), say("unused"))
			withMemory(t, h, memory.Settings{})
			a := agentSpec("crew_agent", "weather")
			a.Memory = true
			if off {
				a.ShortenOldResults = ptr(false)
			}
			tools := map[string]toolFunc{"weather": longReport}
			h.alpha.reply = func(req models.Request) (models.Completion, error) {
				if req.Messages[len(req.Messages)-1].Role == models.RoleTool {
					return models.Completion{Text: "Read.", FinishReason: models.FinishStop, Usage: usage()}, nil
				}
				return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{{ID: "w", Name: "weather", Arguments: `{"city":"Lagos"}`}}}, nil
			}
			for range 11 {
				if out := drive(startIn(t, t.Context(), h, a, "Read the report", "chat"), tools); out.err != nil {
					t.Fatal(out.err)
				}
			}
			h.alpha.reply = func(req models.Request) (models.Completion, error) {
				last := req.Messages[len(req.Messages)-1]
				if strings.Contains(last.Text(), "There is more") {
					return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{{ID: "o2", Name: readOldName,
						Arguments: fmt.Sprintf(`{"id":%s,"from":30000}`, oldID.FindStringSubmatch(last.Text())[1])}}}, nil
				}
				if last.Role == models.RoleTool {
					return models.Completion{Text: last.Text(), FinishReason: models.FinishStop, Usage: usage()}, nil
				}
				id := "1"
				if m := oldID.FindStringSubmatch(req.Messages[3].Text()); m != nil {
					id = m[1]
				}
				if !offers(req, readOldName) {
					return models.Completion{Text: "not offered", FinishReason: models.FinishStop, Usage: usage()}, nil
				}
				return models.Completion{Usage: usage(), ToolCalls: []models.ToolCall{{ID: "o1", Name: readOldName, Arguments: `{"id":` + id + `}`}}}, nil
			}
			out := drive(startIn(t, t.Context(), h, a, "What was the secret word in the first one?", "chat"), tools)
			if out.err != nil {
				t.Fatal(out.err)
			}
			if off {
				if out.completed.GetText() != "not offered" {
					t.Fatalf("with shortening off: %q", out.completed.GetText())
				}
				return
			}
			if !strings.Contains(out.completed.GetText(), "The secret word is mango.") {
				t.Fatalf("got %q", out.completed.GetText())
			}
			if n := progressKinds(out.events, agentosv1.ProgressKind_PROGRESS_KIND_TOOL_STARTED); n != 1 {
				t.Fatalf("the person was told %d times", n)
			}
		})
	}
}

func TestOnlyAnAgentThatUsesTheComputerIsToldAboutIt(t *testing.T) {
	h := newHarness(t, say("ok"), say("ok"))
	out := drive(start(t, t.Context(), h, agentSpec("crew_agent", "weather"), "Hi"), nil)
	if out.err != nil {
		t.Fatal(out.err)
	}
	seen := h.alpha.requests()
	about := seen[len(seen)-1].Messages[0].Text()
	if !strings.Contains(about, "Today is ") || strings.Contains(about, "shell") || strings.Contains(about, "folder") {
		t.Fatalf("the agent was told %q", about)
	}
}
