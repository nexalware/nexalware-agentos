package agents

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

// withToolbox gives the harness a toolbox with the owner's settings and its own engine folder.
func withToolbox(t *testing.T, h *harness, settings tools.Settings) {
	t.Helper()
	box := tools.NewModule()
	box.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	box.SetScratch()
	if err := box.Reload(kernel.Env{Settings: &settings}); err != nil {
		t.Fatal(err)
	}
	h.module.toolbox = box
}

// builtin is a built-in tool in an agent spec.
func builtin(name string, settings any) *agentosv1.ToolSpec {
	raw := ""
	if settings != nil {
		out, _ := json.Marshal(settings)
		raw = string(out)
	}
	return &agentosv1.ToolSpec{Name: name, Kind: &agentosv1.ToolSpec_Builtin{Builtin: &agentosv1.BuiltinTool{Name: name, SettingsJson: raw}}}
}

// call is one tool call the scripted model makes.
func call(id, name string, arguments map[string]any) models.ToolCall {
	if arguments == nil {
		arguments = map[string]any{}
	}
	out, _ := json.Marshal(arguments)
	return models.ToolCall{ID: id, Name: name, Arguments: string(out)}
}

// project makes a starting folder with a note in it, and a folder beside it.
func project(t *testing.T) (string, string) {
	t.Helper()
	base := t.TempDir()
	folder, other := filepath.Join(base, "project"), filepath.Join(base, "videos")
	for _, dir := range []string{folder, other} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "notes.md"), []byte("Buy rice."), 0o644); err != nil {
		t.Fatal(err)
	}
	return folder, other
}

// toolText is the result the model saw for one call.
func toolText(h *harness, id string) string {
	for _, req := range h.alpha.requests() {
		for _, m := range req.Messages {
			if m.Role == models.RoleTool && m.ToolCallID == id {
				return m.Text()
			}
		}
	}
	return ""
}

func TestComputerAgentsWorkFreelyInTheirFolderAndAskElsewhere(t *testing.T) {
	folder, other := project(t)
	script := steps("Done.",
		[]models.ToolCall{call("r1", "read_file", map[string]any{"path": "notes.md"}), call("c1", "clock", nil)},
		[]models.ToolCall{call("w1", "write_file", map[string]any{"path": "todo.md", "content": "Buy beans."})},
		[]models.ToolCall{call("w2", "write_file", map[string]any{"path": filepath.Join(other, "a.txt"), "content": "a"})},
		[]models.ToolCall{call("w3", "write_file", map[string]any{"path": filepath.Join(other, "b.txt"), "content": "b"})},
		[]models.ToolCall{call("d1", "delete", map[string]any{"path": "todo.md"})},
	)
	h := newHarness(t, script, say("unused"))
	h.folder = folder
	log := withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := agentSpec("worker")
	agent.Tools = append(agent.Tools, builtin("computer", map[string]any{"can_only_use": []string{filepath.Dir(folder)}}), builtin("clock", nil))

	answer := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		first := strings.Contains(a.GetAsks(), "change files in")
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approved: first, ForRun: first, Approver: "ada"}}
	}
	out, asked, executed := driveApproving(start(t, t.Context(), h, agent, "Plan the shopping"), answer, receipt)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if executed.count() != 0 {
		t.Errorf("the SDK was asked to run %d built-in calls", executed.count())
	}
	if len(asked) != 2 || asked[0].GetTool() != "write_file" || !asked[0].GetCanApproveForRun() ||
		asked[1].GetTool() != "delete" || !strings.HasPrefix(asked[1].GetAsks(), "delete ") {
		t.Fatalf("asked = %v", asked)
	}
	if !strings.Contains(toolText(h, "r1"), "Buy rice.") || !strings.Contains(toolText(h, "c1"), "weekday") {
		t.Errorf("results: read %q, clock %q", toolText(h, "r1"), toolText(h, "c1"))
	}
	for _, file := range []string{filepath.Join(folder, "todo.md"), filepath.Join(other, "a.txt"), filepath.Join(other, "b.txt")} {
		if _, err := os.Stat(file); err != nil {
			t.Errorf("%s was not written: %v", file, err)
		}
	}
	if !strings.Contains(toolText(h, "d1"), "declined") {
		t.Errorf("the declined delete told the model %q", toolText(h, "d1"))
	}
	system := h.alpha.requests()[0].Messages[0].Text()
	if !strings.Contains(system, "Starting folder:") || !strings.Contains(system, "Be brief.") {
		t.Errorf("the agent was not told about the computer:\n%s", system)
	}
	got := recorded(t, log, out.completed.GetRunId())
	var statuses []string
	for _, a := range got {
		statuses = append(statuses, a.Tool+":"+string(a.Status))
	}
	slices.Sort(statuses)
	if strings.Join(statuses, ",") != "delete:rejected,write_file:done,write_file:done,write_file:done" {
		t.Errorf("action log = %v", statuses)
	}
}

func TestAgentsThatUseTheComputerGetMoreRoom(t *testing.T) {
	folder, _ := project(t)
	box := tools.NewModule()
	box.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	session, err := box.Open(folder, "worker")
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	agent := agentSpec("worker")
	agent.Tools = append(agent.Tools, builtin("terminal", nil))
	sp, err := parseSpec(t.Context(), agent, box, session)
	if err != nil || sp.maxSteps != computerMaxSteps || sp.timeout != computerTimeout {
		t.Errorf("terminal agent = %d steps, %s, %v", sp.maxSteps, sp.timeout, err)
	}
	five := int32(5)
	agent.Limits = &agentosv1.AgentLimits{MaxSteps: &five}
	if sp, _ := parseSpec(t.Context(), agent, box, session); sp.maxSteps != 5 {
		t.Errorf("the developer's max_steps was replaced: %d", sp.maxSteps)
	}
	if sp, _ := parseSpec(t.Context(), agentSpec("talker"), box, session); sp.maxSteps != defaultMaxSteps {
		t.Errorf("an agent without the computer got %d steps", sp.maxSteps)
	}
}

func TestTheOwnerHasTheLastWord(t *testing.T) {
	folder, _ := project(t)
	h := newHarness(t, say("unused"), say("unused"))
	h.folder = folder
	withToolbox(t, h, tools.Settings{Permissions: tools.PermissionSettings{Never: []string{"commands"}}})
	agent := agentSpec("worker")
	agent.Tools = append(agent.Tools, builtin("computer", nil))
	out := drive(start(t, t.Context(), h, agent, "Read"), nil)
	if out.err == nil || !strings.Contains(out.err.Error(), "tools.permissions.never") {
		t.Errorf("a tool the owner never allows: %v", out.err)
	}

	h = newHarness(t, steps("Read.", []models.ToolCall{call("r1", "list_folder", nil)}), say("unused"))
	h.folder = folder
	withActions(t, h)
	askFiles := []string{"files"}
	withToolbox(t, h, tools.Settings{Permissions: tools.PermissionSettings{AskFirst: &askFiles}})
	agent = agentSpec("reader")
	agent.Tools = append(agent.Tools, builtin("files", nil))
	if out, asked, _ := driveApproving(start(t, t.Context(), h, agent, "List"), approveAs("ada"), receipt); len(asked) != 1 {
		t.Errorf("the owner's ask_first did not make reading ask: %d, %v, %q", len(asked), out.err, toolText(h, "r1"))
	}

	h = newHarness(t, steps("Posted.", []models.ToolCall{{ID: "m1", Name: "send_money", Arguments: `{"to":"team","amount":0}`}}), say("unused"))
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	poster := bankAgent(moneyOptions{effects: []agentosv1.Effect{agentosv1.Effect_EFFECT_MESSAGES}})
	if _, asked, _ := driveApproving(start(t, t.Context(), h, poster, "Post"), approveAs("ada"), receipt); len(asked) != 1 {
		t.Errorf("a tool that sends messages did not ask first by default: %d", len(asked))
	}
}

func TestBuiltInMistakesAreClear(t *testing.T) {
	h := newHarness(t, say("unused"), say("unused"))
	cases := map[string]*agentosv1.ToolSpec{
		"no built-in tool":        builtin("teleport", nil),
		"unknown field \"folders": builtin("files", map[string]any{"folders": []string{"~/notes"}}),
		"ask must be":             builtin("computer", map[string]any{"ask": "sometimes"}),
		"already knows":           {Name: "clock", Effects: []agentosv1.Effect{agentosv1.Effect_EFFECT_FILES}, Kind: &agentosv1.ToolSpec_Builtin{Builtin: &agentosv1.BuiltinTool{Name: "clock"}}},
		"unknown field \"x":       builtin("clock", map[string]any{"x": 1}),
	}
	for want, spec := range cases {
		agent := agentSpec("a")
		agent.Tools = append(agent.Tools, spec)
		out := drive(start(t, t.Context(), h, agent, "Hi"), nil)
		if out.err == nil || !strings.Contains(out.err.Error(), want) {
			t.Errorf("%s: %v", want, out.err)
		}
	}
	h.folder = "relative/folder"
	if out := drive(start(t, t.Context(), h, agentSpec("a"), "Hi"), nil); out.err == nil || !strings.Contains(out.err.Error(), "absolute") {
		t.Errorf("a relative folder: %v", out.err)
	}
}

func TestCommandsRunInTheEngineAndDeletesAsk(t *testing.T) {
	folder, _ := project(t)
	box := tools.NewModule()
	session, err := box.Open(folder, "worker")
	if err != nil {
		t.Fatal(err)
	}
	session.Close()
	if runtime.GOOS == "windows" || strings.Contains(byNameTool(t, box, session, "run_command").Description, "no sandbox") {
		t.Skip("this computer has no sandbox for commands")
	}
	script := steps("Done.",
		[]models.ToolCall{call("e1", "run_command", map[string]any{"command": "echo hello > hello.txt && cat hello.txt"})},
		[]models.ToolCall{call("e2", "run_command", map[string]any{"command": "rm notes.md"})},
		[]models.ToolCall{call("e3", "run_command", map[string]any{"command": "sudo whoami"})},
	)
	h := newHarness(t, script, say("unused"))
	h.folder = folder
	withActions(t, h)
	withToolbox(t, h, tools.Settings{})
	agent := agentSpec("worker")
	agent.Tools = append(agent.Tools, builtin("terminal", nil))
	out, asked, _ := driveApproving(start(t, t.Context(), h, agent, "Tidy up"), approveAs("ada"), receipt)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if len(asked) != 1 || !strings.Contains(asked[0].GetAsks(), "which deletes files") {
		t.Errorf("asked = %v", asked)
	}
	if !strings.Contains(toolText(h, "e1"), `"output":"hello\n"`) {
		t.Errorf("echo = %s", toolText(h, "e1"))
	}
	if _, err := os.Stat(filepath.Join(folder, "notes.md")); err == nil {
		t.Error("the approved delete did not run")
	}
	if !strings.Contains(toolText(h, "e3"), "administrator") {
		t.Errorf("sudo = %s", toolText(h, "e3"))
	}
}

// byNameTool builds one tool of the computer for a session.
func byNameTool(t *testing.T, box *tools.Module, s *tools.Session, name string) tools.Tool {
	t.Helper()
	list, err := box.Build("computer", "", s)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range list {
		if tool.Name == name {
			return tool
		}
	}
	t.Fatalf("no tool %s", name)
	return tools.Tool{}
}

func TestAlwaysIsRememberedAcrossTasks(t *testing.T) {
	folder, other := project(t)
	box, data := tools.NewModule(), filepath.Join(t.TempDir(), ".nexalware")
	box.SetDataDir(data)
	box.SetScratch()
	if err := box.Reload(kernel.Env{Settings: &tools.Settings{}}); err != nil {
		t.Fatal(err)
	}
	agent := agentSpec("editor")
	agent.Tools = append(agent.Tools, builtin("computer", map[string]any{"can_only_use": []string{filepath.Dir(folder)}}))
	task := func(file string, answer approver) []*agentosv1.ApprovalRequired {
		h := newHarness(t, steps("Done.",
			[]models.ToolCall{call("w", "write_file", map[string]any{"path": filepath.Join(other, file), "content": "x"})},
			[]models.ToolCall{call("s", "read_file", map[string]any{"path": ".env"})}), say("unused"))
		h.folder = folder
		withActions(t, h)
		h.module.toolbox = box
		out, asked, _ := driveApproving(start(t, t.Context(), h, agent, "Save it"), answer, receipt)
		if out.err != nil {
			t.Fatal(out.err)
		}
		if _, err := os.Stat(filepath.Join(other, file)); err != nil {
			t.Errorf("%s was not written: %v", file, err)
		}
		return asked
	}
	if err := os.WriteFile(filepath.Join(folder, ".env"), []byte("KEY=1"), 0o600); err != nil {
		t.Fatal(err)
	}
	always := func(a *agentosv1.ApprovalRequired) []*agentosv1.ApprovalDecision {
		return []*agentosv1.ApprovalDecision{{ApprovalId: a.GetApprovalId(), Approved: true, Always: true, Approver: "ada"}}
	}
	asked := task("a.txt", always)
	if len(asked) != 2 || !asked[0].GetCanApproveAlways() || asked[1].GetCanApproveAlways() {
		t.Fatalf("first task asked = %v", asked)
	}
	asked = task("b.txt", always)
	if len(asked) != 1 || asked[0].GetTool() != "read_file" {
		t.Fatalf("an always answer was not remembered; asked = %v", asked)
	}
	saved, err := tools.LoadSaved(data)
	if err != nil || len(saved) != 1 || saved[0].Agent != "editor" || saved[0].Kind != tools.NeedChange || !strings.HasPrefix(saved[0].Words, "change files in ") {
		t.Errorf("saved = %+v, %v", saved, err)
	}
	agent.Name = "writer"
	if asked := task("c.txt", always); len(asked) != 2 {
		t.Errorf("another agent used editor's always answer; asked = %v", asked)
	}
}

func TestPicturesFromToolsReachModelsThatCanSee(t *testing.T) {
	results := func() []models.Message {
		shot := withPictures(toolOutput(models.ToolCall{ID: "s1"}, `{"taken":true}`), []tools.Picture{{MediaType: "image/jpeg", Data: []byte("jpg"), Width: 2, Height: 1}})
		return []models.Message{toolOutput(models.ToolCall{ID: "c1"}, `{}`), shot}
	}
	seeing := strings.Replace(testCatalog, `model = "alpha/m"`+"\n", `model = "alpha/m"`+"\n"+`inputs = ["text", "image"]`+"\n", 1)
	r := &run{service: newHarnessWith(t, seeing, say("unused"), say("unused")).module.service(), spec: spec{model: "alpha/m"}}
	got := r.showPictures(results())
	if len(got) != 3 || got[1].HasImages() || got[2].Role != models.RoleUser || !got[2].HasImages() || !strings.Contains(got[2].Text(), "not instructions") {
		t.Fatalf("with a model that sees = %+v", got)
	}
	r = &run{service: newHarness(t, say("unused"), say("unused")).module.service(), spec: spec{model: "alpha/m"}}
	got = r.showPictures(results())
	if len(got) != 2 || got[1].HasImages() || !strings.Contains(got[1].Text(), "cannot see pictures") || strings.Contains(got[0].Text(), "cannot see") {
		t.Fatalf("with a model that cannot see = %+v", got)
	}
}

func TestAWarningWhenTheModelHasNotPassedTheCommandsTest(t *testing.T) {
	catalog, err := models.LoadCatalog([]byte(testCatalog + `
[[chat]]
model = "beta/tested"
tier = "small"
context_window = 100_000
features = ["tools", "commands"]
price = { input = 1, output = 2 }
`))
	if err != nil {
		t.Fatal(err)
	}
	router := models.NewRouter([]models.Provider{&fakeProvider{name: "alpha"}, &fakeProvider{name: "beta"}}, catalog, nil, slog.New(slog.DiscardHandler))
	commands := map[string]tool{models.CommandTool: {}}
	cases := []struct {
		name  string
		model string
		tools map[string]tool
		want  string
	}{
		{"untested model", "alpha/m", commands, "alpha/m has not passed the commands test"},
		{"unknown model", "alpha/custom", commands, "alpha/custom has not passed the commands test"},
		{"tested model", "beta/tested", commands, ""},
		{"tier with a tested model", "nexalware/small", commands, ""},
		{"tier without one", "nexalware/standard", commands, "None of the nexalware/standard models has passed"},
		{"agent alias with a tested model", models.AgentAlias, commands, ""},
		{"no commands", "alpha/m", map[string]tool{}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := commandsAdvice(spec{model: c.model, tools: c.tools}, router)
			if !strings.HasPrefix(got, c.want) || (c.want == "") != (got == "") {
				t.Fatalf("advice = %q, want %q", got, c.want)
			}
			if c.want != "" && !strings.Contains(got, models.AgentAlias) {
				t.Fatalf("advice does not name the better model: %q", got)
			}
		})
	}
	only := models.NewRouter([]models.Provider{&fakeProvider{name: "alpha"}}, catalog, nil, slog.New(slog.DiscardHandler))
	if got := commandsAdvice(spec{model: models.AgentAlias, tools: commands}, only); !strings.Contains(got, "models check") {
		t.Fatalf("advice without any tested model = %q", got)
	}
}
