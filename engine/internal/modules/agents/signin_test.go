package agents

import (
	"context"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
	"github.com/nexalware/nexalware-agentos/engine/internal/oauth/oauthtest"
)

func signInBox(t *testing.T, h *harness) {
	t.Helper()
	box := tools.NewModule()
	box.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	box.SetScratch()
	key := tools.NewSecretsKey()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := "http://" + ln.Addr().String() + "/signed-in"
	ln.Close()
	settings := &tools.Settings{MCP: tools.MCPSettings{SignInReturnAddress: address}}
	if err := box.Reload(kernel.Env{Settings: settings, Getenv: func(n string) string {
		if n == tools.SecretsKeyName {
			return key
		}
		return ""
	}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = box.Stop(context.Background()) })
	h.module.toolbox = box
}

func hubAgent(t *testing.T, url string) *agentosv1.AgentSpec {
	t.Helper()
	agent := hostingAgent(t, &agentosv1.McpServer{})
	agent.Tools = append(agent.Tools, &agentosv1.ToolSpec{Name: "hub", Kind: &agentosv1.ToolSpec_Mcp{Mcp: &agentosv1.McpServer{
		Url: url, About: "the person's code hub", RunWithoutAsking: []string{"whoami"},
	}}})
	return agent
}

type signInOutcome struct {
	asked     []*agentosv1.SignInRequired
	told      []*agentosv1.Progress
	completed *agentosv1.RunCompleted
	err       error
}

func driveSigningIn(t *testing.T, stream interface {
	Recv() (*agentosv1.AgentEvent, error)
}, who string) signInOutcome {
	t.Helper()
	var out signInOutcome
	for {
		event, err := stream.Recv()
		if errors.Is(err, io.EOF) {
			return out
		}
		if err != nil {
			out.err = err
			return out
		}
		if ask := event.GetSignInRequired(); ask != nil {
			out.asked = append(out.asked, ask)
			if who != "" {
				go func() { _, _ = oauthtest.Click(t, ask.GetLink(), who) }()
			}
		}
		if p := event.GetProgress(); p.GetKind() == agentosv1.ProgressKind_PROGRESS_KIND_SERVICE_UNAVAILABLE {
			out.told = append(out.told, p)
		}
		if done := event.GetCompleted(); done != nil {
			out.completed = done
		}
	}
}

func TestAQuestionAboutAnotherServiceDoesNotWaitForASignIn(t *testing.T) {
	fake := oauthtest.New(t)
	h := newHarness(t, say("Your site is fine."), say("unused"))
	withActions(t, h)
	signInBox(t, h)

	out := driveSigningIn(t, start(t, t.Context(), h, hubAgent(t, fake.URL), "Is my site up?"), "")
	if out.err != nil || out.completed.GetText() != "Your site is fine." {
		t.Fatalf("got %v, %v", out.completed, out.err)
	}
	if len(out.asked) != 0 {
		t.Fatalf("nobody should be asked to sign in to a service the question does not need, asked %v", out.asked)
	}
	system := h.alpha.requests()[0].Messages[0].Text()
	if !strings.Contains(system, "- hub: the person's code hub. Needs the person to sign in first") {
		t.Fatalf("the services note must say hub needs a sign-in:\n%s", system)
	}
}

func TestTheSignInIsAskedWhenTheModelNeedsItThenTheRunCarriesOn(t *testing.T) {
	fake := oauthtest.New(t)
	script := steps("You are ada.",
		[]models.ToolCall{call("f1", findToolsName, map[string]any{"service": "hub", "what": "who am I"})},
		[]models.ToolCall{call("w1", "hub__whoami", nil)},
	)
	h := newHarness(t, script, say("unused"))
	withActions(t, h)
	signInBox(t, h)

	out := driveSigningIn(t, start(t, t.Context(), h, hubAgent(t, fake.URL), "Who am I on the hub?"), "ada")
	if out.err != nil || out.completed.GetText() != "You are ada." {
		t.Fatalf("got %v, %v", out.completed, out.err)
	}
	if len(out.asked) != 1 || out.asked[0].GetServer() != "hub" || !strings.Contains(out.asked[0].GetMessage(), "sign in to Hub") {
		t.Fatalf("the person must be asked once, in plain words: %v", out.asked)
	}
	if !strings.Contains(toolText(h, "f1"), "hub__whoami") {
		t.Fatalf("find_tools must find the signed-in service's tools: %s", toolText(h, "f1"))
	}
	if !strings.Contains(toolText(h, "w1"), "signed in as ada") {
		t.Fatalf("whoami = %s", toolText(h, "w1"))
	}
}

func TestWhenThePersonDoesNotSignInTheAgentCarriesOnWithoutAskingAgain(t *testing.T) {
	fake := oauthtest.New(t)
	script := steps("I could not check the hub.",
		[]models.ToolCall{call("f1", findToolsName, map[string]any{"service": "hub"})},
		[]models.ToolCall{call("f2", findToolsName, map[string]any{"what": "hub repositories"})},
	)
	h := newHarness(t, script, say("unused"))
	withActions(t, h)
	signInBox(t, h)
	agent := hubAgent(t, fake.URL)
	two := 2.0
	agent.Limits = &agentosv1.AgentLimits{TimeoutSeconds: &two}

	out := driveSigningIn(t, start(t, t.Context(), h, agent, "List my hub repositories"), "")
	if out.err != nil || out.completed.GetText() != "I could not check the hub." {
		t.Fatalf("got %v, %v", out.completed, out.err)
	}
	if len(out.asked) != 1 {
		t.Fatalf("the person must be asked once, not again: %v", out.asked)
	}
	if len(out.told) != 1 || out.told[0].GetMessage() != "Signing in to Hub didn't finish, so I'll carry on without it." ||
		!strings.Contains(out.told[0].GetForDeveloper(), "nobody signed in to hub within") {
		t.Fatalf("the person and the developer must be told: %v", out.told)
	}
	for _, id := range []string{"f1", "f2"} {
		if !strings.Contains(toolText(h, id), "did not sign in to hub") {
			t.Fatalf("%s = %s", id, toolText(h, id))
		}
	}
}

func TestCallingAToolOfAServiceThatNeedsASignInAsksThenRunsIt(t *testing.T) {
	fake := oauthtest.New(t)
	h := newHarness(t, steps("You are ada.", []models.ToolCall{call("w1", "hub__whoami", nil)}), say("unused"))
	withActions(t, h)
	signInBox(t, h)

	out := driveSigningIn(t, start(t, t.Context(), h, hubAgent(t, fake.URL), "Who am I on the hub?"), "ada")
	if out.err != nil || len(out.asked) != 1 || !strings.Contains(toolText(h, "w1"), "signed in as ada") {
		t.Fatalf("asked %v, whoami = %s, err %v", out.asked, toolText(h, "w1"), out.err)
	}
}

func TestARefusedToolOfAServiceThatNeedsASignInPointsToFindTools(t *testing.T) {
	fake := oauthtest.New(t)
	model := func(req models.Request) (models.Completion, error) {
		if len(req.Messages) < 3 {
			return models.Completion{}, refuses("hub__whoami")
		}
		return models.Completion{Text: "Done.", FinishReason: models.FinishStop, Usage: usage()}, nil
	}
	h := newHarness(t, model, say("unused"))
	withActions(t, h)
	signInBox(t, h)

	out := driveSigningIn(t, start(t, t.Context(), h, hubAgent(t, fake.URL), "Who am I on the hub?"), "")
	if out.err != nil {
		t.Fatal(out.err)
	}
	if note := lastUserText(h.alpha.requests()[1]); !strings.Contains(note, `hub needs the person to sign in first. Call find_tools with service "hub"`) {
		t.Fatalf("note = %q", note)
	}
}
