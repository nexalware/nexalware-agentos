package agents

import (
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"google.golang.org/genproto/googleapis/rpc/errdetails"
	"google.golang.org/grpc/status"
)

func refuses(tool string) *models.Error {
	return &models.Error{Code: models.CodeRejected, Provider: "alpha", Message: "provider rejected the request",
		Detail: "Tool call validation failed: attempted to call tool '" + tool + "' which was not in request.tools"}
}

func TestAToolTheProviderRefusedIsLoadedAndNamed(t *testing.T) {
	model := func(req models.Request) (models.Completion, error) {
		if !slices.Contains(offered(req), "shop__list_domains") {
			return models.Completion{}, refuses("list_domains")
		}
		return models.Completion{Text: "Done.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	h := newHarness(t, model, say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})

	out := drive(start(t, t.Context(), h, hostingAgent(t, &agentosv1.McpServer{}), "Hi"), nil)
	if out.err != nil {
		t.Fatal(out.err)
	}
	requests := h.alpha.requests()
	if len(requests) != 2 {
		t.Fatalf("want the refused step and one repeat, got %d requests", len(requests))
	}
	if note := lastUserText(requests[1]); !strings.Contains(note, `its exact name is "shop__list_domains"`) {
		t.Fatalf("the model must be told the tool's name, got %q", note)
	}
	if out.completed.GetText() != "Done." || out.completed.GetSteps() != 1 {
		t.Fatalf("got %q after %d steps", out.completed.GetText(), out.completed.GetSteps())
	}
}

func TestAToolThatDoesNotExistGetsTheClosestToolsOnce(t *testing.T) {
	model := func(req models.Request) (models.Completion, error) {
		if !slices.Contains(offered(req), "shop__request_rollback") {
			return models.Completion{}, refuses("rollback_site")
		}
		return models.Completion{Text: "Done.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	h := newHarness(t, model, say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})

	out := drive(start(t, t.Context(), h, hostingAgent(t, &agentosv1.McpServer{}), "Hi"), nil)
	if out.err != nil {
		t.Fatal(out.err)
	}
	requests := h.alpha.requests()
	if len(requests) != 2 {
		t.Fatalf("want one repeat, got %d requests", len(requests))
	}
	if note := lastUserText(requests[1]); !strings.Contains(note, `no tool named "rollback_site"`) || !strings.Contains(note, "shop__request_rollback") {
		t.Fatalf("note = %q", note)
	}
}

func TestARefusedToolIsNeverRepeatedTwice(t *testing.T) {
	cases := map[string]string{"readied tool called wrong again": "list_domains", "nothing like it": "teleport"}
	for name, tool := range cases {
		t.Run(name, func(t *testing.T) {
			model := func(models.Request) (models.Completion, error) { return models.Completion{}, refuses(tool) }
			h := newHarness(t, model, say("unused"))
			withActions(t, h)
			withToolbox(t, h, tools.Settings{})

			out := drive(start(t, t.Context(), h, hostingAgent(t, &agentosv1.McpServer{}), "Hi"), nil)
			want := 2
			if tool == "teleport" {
				want = 1
			}
			if got := len(h.alpha.requests()); got != want {
				t.Fatalf("want %d requests, got %d", want, got)
			}
			if st := status.Convert(out.err); st.Message() != toolSlipForPerson {
				t.Fatalf("the person must be told what happened and what to do, got %q", st.Message())
			}
			if developer := forDeveloper(out.err); !strings.Contains(developer, tool) {
				t.Fatalf("the developer must be told which tool, got %q", developer)
			}
		})
	}
}

func forDeveloper(err error) string {
	for _, d := range status.Convert(err).Details() {
		if info, ok := d.(*errdetails.ErrorInfo); ok {
			return info.GetMetadata()["for_developer"]
		}
	}
	return ""
}

func TestAShortPlanLimitIsWaitedOutAndThePersonIsTold(t *testing.T) {
	var calls atomic.Int32
	limited := func(models.Request) (models.Completion, error) {
		if calls.Add(1) == 1 {
			return models.Completion{}, &models.Error{Code: models.CodeRateLimited, Provider: "alpha",
				Message: "provider rate limit reached", Retryable: true,
				Detail: "Rate limit reached for model `m` in organization `org_secret` on tokens per minute (TPM): " +
					"Limit 8000, Used 7682, Requested 6657. Please try again in 1s."}
		}
		return models.Completion{Text: "Done.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	tooSmall := func(models.Request) (models.Completion, error) {
		return models.Completion{}, &models.Error{Code: models.CodeRejected, Provider: "beta",
			Message: "the request is too large for this provider", Retryable: true,
			Detail: "Request too large for model `m` on input tokens per minute (ITPM): Limit 7000, Requested 8596"}
	}
	h := newHarness(t, limited, tooSmall)

	began := time.Now()
	out := drive(start(t, t.Context(), h, agentSpec("worker"), "Hi"), nil)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if out.completed.GetText() != "Done." {
		t.Fatalf("text = %q", out.completed.GetText())
	}
	if waited := time.Since(began); waited < time.Second {
		t.Fatalf("the agent must wait for the limit, it waited %s", waited)
	}
	var waiting *agentosv1.Progress
	for _, e := range out.events {
		if e.GetProgress().GetKind() == agentosv1.ProgressKind_PROGRESS_KIND_WAITING {
			waiting = e.GetProgress()
		}
	}
	want := "The AI service this app uses is busy, so I'm pausing for about 5 seconds. I'll carry on by myself; you don't need to do anything."
	if waiting.GetMessage() != want {
		t.Fatalf("the person must be told why and what happens next, got %q", waiting.GetMessage())
	}
	developer := waiting.GetForDeveloper()
	if !strings.Contains(developer, "m allows 8,000 tokens a minute on your alpha plan") || !strings.Contains(developer, "waits 2s") ||
		strings.Contains(developer, "org_secret") {
		t.Fatalf("the developer must get the details, got %q", developer)
	}
}

func TestThePersonIsToldAboutWaitingOnlyOnce(t *testing.T) {
	var calls atomic.Int32
	limited := func(models.Request) (models.Completion, error) {
		if calls.Add(1) <= 2 {
			return models.Completion{}, &models.Error{Code: models.CodeRateLimited, Provider: "alpha",
				Message: "provider rate limit reached", Retryable: true,
				Detail: "Rate limit reached for model `m` on tokens per minute (TPM): Limit 8000, Used 7682, " +
					"Requested 6657. Please try again in 100ms."}
		}
		return models.Completion{Text: "Done.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	tooSmall := func(models.Request) (models.Completion, error) {
		return models.Completion{}, &models.Error{Code: models.CodeRejected, Provider: "beta",
			Message: "the request is too large for this provider", Retryable: true,
			Detail: "Request too large for model `m` on input tokens per minute (ITPM): Limit 7000, Requested 8596"}
	}
	h := newHarness(t, limited, tooSmall)

	out := drive(start(t, t.Context(), h, agentSpec("worker"), "Hi"), nil)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if calls.Load() != 3 {
		t.Fatalf("the limit must be waited out twice, the model was called %d times", calls.Load())
	}
	told := 0
	for _, e := range out.events {
		if e.GetProgress().GetKind() == agentosv1.ProgressKind_PROGRESS_KIND_WAITING {
			told++
		}
	}
	if told != 1 {
		t.Fatalf("the person must be told about waiting once, was told %d times", told)
	}
}

func TestTheServicesNoteNamesRealToolsAndFindToolsTakesAnExactName(t *testing.T) {
	h := newHarness(t, steps("Done.", []models.ToolCall{call("f1", findToolsName, map[string]any{"what": "list_env_vars"})}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})

	if out := drive(start(t, t.Context(), h, hostingAgent(t, &agentosv1.McpServer{}), "Hi"), nil); out.err != nil {
		t.Fatal(out.err)
	}
	requests := h.alpha.requests()
	system := requests[0].Messages[0].Text()
	if !strings.Contains(system, "e.g. shop__list_") || !strings.Contains(system, "Call only tools you have") {
		t.Fatalf("the services note must name real tools:\n%s", system)
	}
	if found := toolText(h, "f1"); !strings.Contains(found, `"tool":"shop__list_env_vars"`) {
		t.Fatalf("find_tools = %s", found)
	}
	if !slices.Contains(offered(requests[1]), "shop__list_env_vars") {
		t.Fatalf("the named tool must be ready next step, got %v", offered(requests[1]))
	}
}

func TestARunThatTakesTooLongTellsThePersonPlainly(t *testing.T) {
	h := newHarness(t, say("unused"), say("unused"))
	h.alpha.delay = 3 * time.Second
	a := agentSpec("worker")
	one := 1.0
	a.Limits = &agentosv1.AgentLimits{TimeoutSeconds: &one}

	out := drive(start(t, t.Context(), h, a, "Hi"), nil)
	if st := status.Convert(out.err); st.Message() != tookTooLong {
		t.Fatalf("the person must be told plainly, got %q", st.Message())
	}
	if developer := forDeveloper(out.err); !strings.Contains(developer, "timeout_seconds") {
		t.Fatalf("the developer must be told which limit, got %q", developer)
	}
}

func badArguments(tool string) *models.Error {
	return &models.Error{Code: models.CodeRejected, Provider: "alpha", Message: "provider rejected the request",
		Detail: "tool call validation failed: parameters for tool " + tool + " did not match schema: errors: [missing properties: 'domain']"}
}

func TestRefusedArgumentsAreExplainedToTheModelOnce(t *testing.T) {
	model := func(req models.Request) (models.Completion, error) {
		if !strings.Contains(lastUserText(req), "did not follow its rules") {
			return models.Completion{}, badArguments("shop__get_domain_config")
		}
		return models.Completion{Text: "Done.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	h := newHarness(t, model, say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})

	out := drive(start(t, t.Context(), h, hostingAgent(t, &agentosv1.McpServer{}), "Hi"), nil)
	if out.err != nil || out.completed.GetText() != "Done." {
		t.Fatalf("got %v, %v", out.completed, out.err)
	}
	if note := lastUserText(h.alpha.requests()[1]); !strings.Contains(note, "shop__get_domain_config") || !strings.Contains(note, "missing properties: 'domain'") {
		t.Fatalf("note = %q", note)
	}
}

func TestArgumentsRefusedAgainStopWithPlainWords(t *testing.T) {
	model := func(models.Request) (models.Completion, error) {
		return models.Completion{}, badArguments("shop__get_domain_config")
	}
	h := newHarness(t, model, say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})

	out := drive(start(t, t.Context(), h, hostingAgent(t, &agentosv1.McpServer{}), "Hi"), nil)
	if got := len(h.alpha.requests()); got != 2 {
		t.Fatalf("want one repeat, got %d requests", got)
	}
	if st := status.Convert(out.err); st.Message() != models.RefusedForPerson {
		t.Fatalf("the person must get plain words, got %q", st.Message())
	}
	if developer := forDeveloper(out.err); !strings.Contains(developer, "shop__get_domain_config") {
		t.Fatalf("developer = %q", developer)
	}
}

func TestAnyOtherRefusalGivesThePersonPlainWords(t *testing.T) {
	refused := func(models.Request) (models.Completion, error) {
		return models.Completion{}, &models.Error{Code: models.CodeRejected, Provider: "alpha", Message: "provider rejected the request",
			Detail: "content policy: something odd"}
	}
	h := newHarness(t, refused, refused)

	out := drive(start(t, t.Context(), h, agentSpec("worker"), "Hi"), nil)
	if st := status.Convert(out.err); st.Message() != models.RefusedForPerson {
		t.Fatalf("the person must get plain words, got %q", st.Message())
	}
	if developer := forDeveloper(out.err); !strings.Contains(developer, "content policy: something odd") {
		t.Fatalf("the developer must get the provider's reason, got %q", developer)
	}
}
