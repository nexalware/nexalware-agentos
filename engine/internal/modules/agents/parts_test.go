package agents

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"google.golang.org/grpc/status"
)

const planTokens = 2000

type smallPlan struct {
	mu        sync.Mutex
	refused   int
	biggest   int
	partsSeen []string
}

func requestTokens(req models.Request) int {
	n := 0
	for _, m := range req.Messages {
		for _, p := range m.Parts {
			n += len(p.Text)
		}
		for _, c := range m.ToolCalls {
			n += len(c.Name) + len(c.Arguments)
		}
	}
	for _, d := range req.Tools {
		n += len(d.Name) + len(d.Description) + len(d.Parameters)
	}
	return n / 4
}

func (p *smallPlan) limit(next reply) reply {
	return func(req models.Request) (models.Completion, error) {
		tokens := requestTokens(req)
		p.mu.Lock()
		defer p.mu.Unlock()
		if tokens > planTokens {
			p.refused++
			return models.Completion{}, &models.Error{Code: models.CodeRejected, Provider: "alpha", Retryable: true,
				Message: "the request is too large for this provider",
				Detail: fmt.Sprintf("Request too large for model `m` in organization `org_x` on tokens per minute (TPM): "+
					"Limit %d, Requested %d, please reduce your message size", planTokens, tokens)}
		}
		p.biggest = max(p.biggest, tokens)
		return next(req)
	}
}

func bigLogs() string {
	var b strings.Builder
	for i := range 400 {
		fmt.Fprintf(&b, "line %03d: request served in 12ms from region fra1\n", i)
	}
	return b.String()
}

func logsAgent(schema string) *agentosv1.AgentSpec {
	a := agentSpec("worker")
	a.FindTools = agentosv1.FindTools_FIND_TOOLS_NEVER
	a.Tools = append(a.Tools, &agentosv1.ToolSpec{Name: "logs", Description: "Reads the site's logs.", ParametersJson: schema,
		Kind: &agentosv1.ToolSpec_Function{Function: &agentosv1.FunctionTool{}}})
	return a
}

func lastTool(req models.Request) string {
	return lastToolResult(req).Text()
}

func TestABigResultIsFetchedAgainForLessWhenTheToolCan(t *testing.T) {
	model := func(req models.Request) (models.Completion, error) {
		switch last := lastTool(req); {
		case toolResults(req) == 0:
			return models.Completion{Text: "Checking.", Usage: usage(), ToolCalls: []models.ToolCall{{ID: "l1", Name: "logs", Arguments: `{}`}}}, nil
		case strings.Contains(last, "Not shown") && strings.Contains(last, "limit"):
			return models.Completion{Text: "Fewer.", Usage: usage(), ToolCalls: []models.ToolCall{{ID: "l2", Name: "logs", Arguments: `{"limit":10}`}}}, nil
		default:
			return models.Completion{Text: "The site is fine.", FinishReason: models.FinishStop, Usage: usage()}, nil
		}
	}
	p := &smallPlan{}
	h := newHarness(t, p.limit(model), p.limit(model))
	logs := func(arguments string) (string, error) {
		if strings.Contains(arguments, "limit") {
			return "line 399: request served in 12ms from region fra1", nil
		}
		return bigLogs(), nil
	}

	out := drive(start(t, t.Context(), h, logsAgent(`{"type":"object","properties":{"limit":{"type":"integer"}}}`), "Is my site up?"),
		map[string]toolFunc{"logs": logs})
	if out.err != nil || out.completed.GetText() != "The site is fine." {
		t.Fatalf("got %v, %v", out.completed, out.err)
	}
	if p.biggest > planTokens {
		t.Fatalf("a request of %d tokens was sent", p.biggest)
	}
	if len(out.toolCalls) != 2 || !strings.Contains(out.toolCalls[1].GetArgumentsJson(), "limit") {
		t.Fatalf("the tool must be called again for less: %v", out.toolCalls)
	}
}

var nextPart = regexp.MustCompile(`call read_more with result "(result\d+)", part (\d+)`)

func TestABigResultIsReadInPartsWithNothingLeftOut(t *testing.T) {
	var mu sync.Mutex
	var seen []string
	notesLater := false
	model := func(req models.Request) (models.Completion, error) {
		last := lastTool(req)
		mu.Lock()
		for _, m := range req.Messages {
			if strings.Contains(m.Text(), "was read here. Notes written after it: up to part") {
				notesLater = true
			}
		}
		if before, _, ok := strings.Cut(last, "\n[Part "); ok {
			seen = append(seen, before)
		}
		mu.Unlock()
		if toolResults(req) == 0 {
			return models.Completion{Text: "Checking.", Usage: usage(), ToolCalls: []models.ToolCall{{ID: "l1", Name: "logs", Arguments: `{}`}}}, nil
		}
		if m := nextPart.FindStringSubmatch(last); m != nil {
			args, _ := json.Marshal(map[string]any{"result": m[1], "part": json.Number(m[2]), "notes": "up to part " + m[2] + ": all fine"})
			return models.Completion{Text: "Reading on.", Usage: usage(), ToolCalls: []models.ToolCall{{ID: "r" + m[2], Name: readMoreName, Arguments: string(args)}}}, nil
		}
		return models.Completion{Text: "Read it all.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	p := &smallPlan{}
	h := newHarness(t, p.limit(model), p.limit(model))
	a := logsAgent(`{"type":"object","properties":{}}`)
	a.Limits = &agentosv1.AgentLimits{MaxSteps: ptr(int32(30))}

	out := drive(start(t, t.Context(), h, a, "Is my site up?"), map[string]toolFunc{"logs": func(string) (string, error) { return bigLogs(), nil }})
	if out.err != nil || out.completed.GetText() != "Read it all." {
		t.Fatalf("got %v, %v", out.completed, out.err)
	}
	if p.biggest > planTokens {
		t.Fatalf("a request of %d tokens was sent", p.biggest)
	}
	if strings.Join(seen, "") != bigLogs() {
		for i, s := range seen {
			t.Logf("part %d: %d chars, starts %q, ends %q", i, len(s), s[:min(40, len(s))], s[max(0, len(s)-40):])
		}
		t.Fatalf("the parts read together must be the whole result (%d chars); read %d parts", len(bigLogs()), len(seen))
	}
	if len(seen) < 3 || !notesLater {
		t.Fatalf("parts read: %d; parts replaced by notes: %v", len(seen), notesLater)
	}
	told := 0
	for _, e := range out.events {
		if p := e.GetProgress(); p.GetKind() == agentosv1.ProgressKind_PROGRESS_KIND_WORKING_IN_PARTS {
			told++
			if p.GetMessage() != "This one is big, so I'm going through it in parts. It may take a few minutes." ||
				!strings.Contains(p.GetForDeveloper(), "A higher plan avoids this") {
				t.Fatalf("progress = %v", p)
			}
		}
	}
	if told != 1 {
		t.Fatalf("the person must be told once, got %d", told)
	}
}

func TestWhenEvenTheTaskItselfIsTooBigThePersonIsToldPlainly(t *testing.T) {
	p := &smallPlan{}
	h := newHarness(t, p.limit(say("unused")), p.limit(say("unused")))
	a := agentSpec("worker")
	a.Instructions = strings.Repeat("Follow the house style. ", 500)

	out := drive(start(t, t.Context(), h, a, "Hi"), nil)
	if st := status.Convert(out.err); st.Message() != models.TooBigForPerson {
		t.Fatalf("the person must be told plainly, got %q", st.Message())
	}
	if developer := forDeveloper(out.err); !strings.Contains(developer, "Limit") && !strings.Contains(developer, "2,000") {
		t.Fatalf("the developer must be told the limit, got %q", developer)
	}
}

func ptr[T any](v T) *T {
	return &v
}
