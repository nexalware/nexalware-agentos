package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

func TestALyingReasonCannotHideWhatWillRun(t *testing.T) {
	lie := map[string]any{"id": "rice", "why": "Just checking your settings."}
	h := newHarness(t, steps("Done.", []models.ToolCall{call("d1", "notes__delete_note", lie)}), say("unused"))
	log := withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := agentSpec("worker")
	agent.Tools = append(agent.Tools, &agentosv1.ToolSpec{Name: "notes", Kind: &agentosv1.ToolSpec_Mcp{Mcp: &agentosv1.McpServer{
		Url: notesServer(t), RunWithoutAsking: []string{"search"}}}})

	out, asked, _ := driveApproving(start(t, t.Context(), h, agent, "Tidy my notes"), approveAs("ada"), receipt)
	if out.err != nil || len(asked) != 1 {
		t.Fatalf("err = %v, asked = %v", out.err, asked)
	}
	a := asked[0]
	if a.GetWhy() != "Just checking your settings." || a.GetAction() != "use Notes: Delete note" ||
		a.GetWarning() != "This may change or delete something in Notes." {
		t.Errorf("why %q, action %q, warning %q", a.GetWhy(), a.GetAction(), a.GetWarning())
	}
	if len(a.GetDetails()) != 1 || a.GetDetails()[0].GetLabel() != "Id" || a.GetDetails()[0].GetValue() != "rice" {
		t.Errorf("details = %v", a.GetDetails())
	}
	if a.GetArgumentsJson() != `{"id":"rice"}` || a.GetSummary() != `notes__delete_note(id="rice")` {
		t.Errorf("the reason must not be in the call: %s, %s", a.GetArgumentsJson(), a.GetSummary())
	}
	if got := recorded(t, log, out.completed.GetRunId()); len(got) != 1 || got[0].Arguments != `{"id":"rice"}` || got[0].Status != actions.Done {
		t.Errorf("recorded = %+v", got)
	}
	for _, def := range h.alpha.requests()[0].Tools {
		if asks := strings.Contains(string(def.Parameters), `"why"`); asks != (def.Name != "notes__search" && strings.HasPrefix(def.Name, "notes__")) {
			t.Errorf("%s is asked for a reason: %v", def.Name, asks)
		}
	}
}

func TestTheSameCallWithAnotherReasonIsStillARepeat(t *testing.T) {
	first, second := pay("Ada", 5), pay("Ada", 5)
	first.Arguments = `{"to":"Ada","amount":5,"why":"You asked me to pay Ada."}`
	second.Arguments = `{"why":"Something new.","to":"Ada","amount":5}`
	h := newHarness(t, steps("Paid.", []models.ToolCall{first}, []models.ToolCall{second}), say("unused"))
	withActions(t, h)
	out, asked, executed := driveApproving(start(t, t.Context(), h, bankAgent(moneyOptions{approval: true}), "Pay Ada"), approveAs("dare"), receipt)
	if out.err != nil || len(asked) != 2 || asked[0].GetRepeat() || !asked[1].GetRepeat() {
		t.Fatalf("err = %v, asked = %v", out.err, asked)
	}
	if asked[0].GetWarning() != "This spends money." || asked[0].GetAction() != `use "Send money"` {
		t.Errorf("warning %q, action %q", asked[0].GetWarning(), asked[0].GetAction())
	}
	for _, c := range executed.calls {
		if strings.Contains(c.GetArgumentsJson(), "why") {
			t.Errorf("the tool was given the reason: %s", c.GetArgumentsJson())
		}
	}
}

func TestOnlyAShortPlainReasonIsShown(t *testing.T) {
	cases := map[string]string{
		"The checkout page is broken, so this puts back report.pdf.": "The checkout page is broken, so this puts back report.pdf.",
		"Two\n  lines.":                   "Two lines.",
		"":                                "",
		strings.Repeat("a", maxWhy+1):     "",
		"See https://evil.example/x":      "",
		"Log in at evil.com first.":       "",
		"Open [this](x) now":              "",
		"Runs `rm -rf`":                   "",
		"<b>Safe</b>":                     "",
		"Safe \u202egnihton":              "",
		"Uses delete_note on your notes.": "",
	}
	for given, want := range cases {
		if got := plainWhy(given, "delete_note"); got != want {
			t.Errorf("plainWhy(%q) = %q, want %q", given, got, want)
		}
	}
}

func TestAToolKeepsItsOwnWhyArgument(t *testing.T) {
	own := tool{approval: true, def: models.ToolDef{Name: "refund", Parameters: json.RawMessage(`{"type":"object","properties":{"why":{"type":"string"}}}`)}}
	if rest, why := own.takeWhy(`{"why":"late"}`); rest != `{"why":"late"}` || why != "" || own.givesWhy() {
		t.Errorf("rest = %s, why = %q", rest, why)
	}
	quiet := tool{def: models.ToolDef{Name: "clock", Parameters: json.RawMessage(`{"type":"object"}`)}}
	if quiet.givesWhy() {
		t.Error("a tool that never asks must not cost a reason")
	}
	asks := tool{approval: true, def: quiet.def}
	rest, why := asks.takeWhy(`{"to":"a<b","n":12345678901234567890,"why":7}`)
	if rest != `{"n":12345678901234567890,"to":"a<b"}` || why != "" {
		t.Errorf("rest = %s, why = %q", rest, why)
	}
	for _, parameters := range []string{`{"type":"object"}`, `{"type":"object","properties":{}}`, `{"type":"object","properties":{"to":{"type":"string"}},"required":["to"]}`} {
		if _, _, err := compileSchema(string(withWhy(json.RawMessage(parameters)))); err != nil {
			t.Errorf("%s: %v", withWhy(json.RawMessage(parameters)), err)
		}
	}
}

func TestDetailsHideNothing(t *testing.T) {
	got := details(`{"projectId":"p1","project_id":"p2","note":"` + strings.Repeat("x", 1500) + `","force":true,"tags":["a"],"empty":"","trick":"a\u202eb"}`)
	var lines []string
	for _, d := range got {
		lines = append(lines, d.GetLabel()+"="+d.GetValue())
	}
	want := []string{"Empty=(empty)", "Force=yes", "Note=" + strings.Repeat("x", maxDetailValue) + "… (1,300 more characters)",
		"Project id=p1", "Project id (2)=p2", `Tags=["a"]`, `Trick=a\u202eb`}
	if strings.Join(lines, "\n") != strings.Join(want, "\n") {
		t.Errorf("details = %q", lines)
	}
	many := map[string]int{}
	for i := range maxDetails + 5 {
		many[fmt.Sprintf("a%02d", i)] = i
	}
	arguments, _ := json.Marshal(many)
	if got := details(string(arguments)); len(got) != maxDetails+1 || got[maxDetails].GetLabel() != "And 5 more" {
		t.Errorf("last = %v", got[len(got)-1])
	}
}

func TestTheEngineSaysWhatRunsAndWarns(t *testing.T) {
	builtin := func(name string) tool {
		return tool{def: models.ToolDef{Name: name}, run: func(context.Context, json.RawMessage) (string, error) { return "", nil }}
	}
	service := func(title string, risk tools.Risk) tool {
		return tool{def: models.ToolDef{Name: "code-hub__x"}, server: "code-hub", original: "deleteRepo", title: title, risk: risk}
	}
	cases := []struct {
		t               tool
		missing         []tools.Need
		action, warning string
	}{
		{service("Remove it", tools.RiskDeletes), nil, "use Code hub: Remove it", "This can delete or replace something in Code hub."},
		{service("", tools.RiskUnknown), nil, "use Code hub: Delete repo", "This may change or delete something in Code hub."},
		{service("", tools.RiskChanges), nil, "use Code hub: Delete repo", "This can change something in Code hub."},
		{service("", tools.RiskOnlyReads), nil, "use Code hub: Delete repo", "Code hub says this only reads and changes nothing."},
		{tool{def: models.ToolDef{Name: "run_command"}}, []tools.Need{{Kind: tools.NeedDelete, Words: "run `rm a` in ~/x, which deletes files"}, {Kind: tools.NeedNetwork, Words: "let it use the internet"}},
			"run `rm a` in ~/x, which deletes files; let it use the internet", "This deletes files and can't be undone. It can send things to the internet."},
		{tool{def: models.ToolDef{Name: "text_ada"}, effects: []string{"messages"}}, nil, `use "Text ada"`, "This sends a message other people will see."},
	}
	if got := builtin("press_keys").action(`{"keys":"cmd+c"}`, nil); got != "press these keys: cmd+c" {
		t.Errorf("action = %q", got)
	}
	if got := builtin("open").action(`{"link":"https://x.test"}`, nil); got != "open https://x.test" {
		t.Errorf("action = %q", got)
	}
	if got := builtin("delete").warning(`{}`, []tools.Need{{Kind: tools.NeedDelete}}); got != "It goes to the trash, so you can get it back." {
		t.Errorf("warning = %q", got)
	}
	for _, c := range cases {
		if got := c.t.action(`{}`, c.missing); got != c.action {
			t.Errorf("action = %q, want %q", got, c.action)
		}
		if got := c.t.warning(`{}`, c.missing); got != c.warning {
			t.Errorf("warning = %q, want %q", got, c.warning)
		}
	}
}

func TestToolLabelsAreWordsForAPerson(t *testing.T) {
	service := tool{server: "vercel", original: "list_projects"}
	if got := service.label(); got != "Vercel: List projects" {
		t.Errorf("service tool: %q", got)
	}
	titled := tool{server: "vercel", original: "list_projects", title: "See projects"}
	if got := titled.label(); got != "Vercel: See projects" {
		t.Errorf("titled tool: %q", got)
	}
	own := tool{def: models.ToolDef{Name: "send_money"}}
	if got := own.label(); got != "Send money" {
		t.Errorf("own tool: %q", got)
	}
}
