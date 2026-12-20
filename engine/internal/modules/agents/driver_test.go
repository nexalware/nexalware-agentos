package agents

import (
	"io"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost/drivertest"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

// withToolDriver starts the test tool driver, made with the driver kit, as "weather", and gives it
// to the harness's toolbox with the owner's settings.
func withToolDriver(t *testing.T, h *harness, settings tools.Settings) {
	t.Helper()
	program, err := drivertest.BuildTool(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	d := driverhost.New(driverhost.Spec{Name: "weather", Kind: driverhost.KindTool, Command: []string{program}, Dir: t.TempDir()},
		slog.New(slog.NewTextHandler(io.Discard, nil)))
	d.Start()
	t.Cleanup(func() { _ = d.Stop(t.Context()) })
	for deadline := time.Now().Add(30 * time.Second); d.Status().State != driverhost.Ready; {
		if time.Now().After(deadline) {
			t.Fatalf("the tool driver did not start: %+v", d.Status())
		}
		time.Sleep(20 * time.Millisecond)
	}
	box := tools.NewModule()
	box.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	box.SetScratch()
	if err := box.Reload(kernel.Env{Settings: &settings, Drivers: []*driverhost.Driver{d}}); err != nil {
		t.Fatal(err)
	}
	h.module.toolbox = box
}

// weatherTools is the weather driver's tools in an agent spec.
func weatherTools(choice *agentosv1.DriverTools) *agentosv1.ToolSpec {
	return &agentosv1.ToolSpec{Name: "weather", Kind: &agentosv1.ToolSpec_Driver{Driver: choice}}
}

func TestToolDriversGiveAgentsToolsThatFollowTheRules(t *testing.T) {
	script := steps("Done.",
		[]models.ToolCall{call("f1", "weather__forecast", map[string]any{"city": "Lagos"})},
		[]models.ToolCall{call("a1", "weather__send_alert", map[string]any{"city": "Lagos"})},
		[]models.ToolCall{call("b1", "weather__broken", map[string]any{"city": "Atlantis"})},
		[]models.ToolCall{call("c1", "weather__crash", map[string]any{"city": "Kano"})},
	)
	h := newHarness(t, script, say("unused"))
	log := withActions(t, h)
	withToolDriver(t, h, tools.Settings{})
	agent := agentSpec("worker")
	agent.FindTools = agentosv1.FindTools_FIND_TOOLS_NEVER
	agent.Tools = append(agent.Tools, weatherTools(&agentosv1.DriverTools{NeverUseTheseTools: []string{"hidden"}}))

	out, asked, executed := driveApproving(start(t, t.Context(), h, agent, "Warn the team about Lagos"), approveAs("ada"), receipt)
	if out.err != nil {
		t.Fatal(out.err)
	}
	if executed.count() != 0 {
		t.Errorf("the SDK was asked to run %d driver calls", executed.count())
	}
	if len(asked) != 1 || asked[0].GetTool() != "weather__send_alert" || asked[0].GetAsks() != "use send_alert of the weather tool driver" {
		t.Fatalf("asked = %v", asked)
	}
	forecast := toolText(h, "f1")
	if !strings.Contains(forecast, "sunny in Lagos for u1 call ") || strings.HasSuffix(strings.TrimSpace(forecast), "call") {
		t.Errorf("forecast = %q", forecast)
	}
	if !strings.Contains(toolText(h, "a1"), "alert sent about Lagos") {
		t.Errorf("alert = %q", toolText(h, "a1"))
	}
	if !strings.Contains(toolText(h, "b1"), `no city named "Atlantis"`) {
		t.Errorf("broken = %q", toolText(h, "b1"))
	}
	if crash := toolText(h, "c1"); strings.Contains(crash, "hunter2") || !strings.Contains(crash, "crash failed") {
		t.Errorf("crash = %q", crash)
	}
	var offered []string
	for _, def := range h.alpha.requests()[0].Tools {
		offered = append(offered, def.Name)
	}
	if !slices.Contains(offered, "weather__forecast") || slices.Contains(offered, "weather__hidden") {
		t.Errorf("offered = %v", offered)
	}
	logged := recorded(t, log, out.completed.GetRunId())
	at := slices.IndexFunc(logged, func(a actions.Action) bool { return a.Tool == "weather__send_alert" })
	if at < 0 || !slices.Contains(logged[at].Effects, "messages") || logged[at].Status != actions.Done {
		t.Errorf("action log = %+v", logged)
	}
}

func TestToolDriverMistakesAreClear(t *testing.T) {
	h := newHarness(t, say("unused"), say("unused"))
	withToolDriver(t, h, tools.Settings{})
	for choice, want := range map[*agentosv1.ToolSpec]string{
		weatherTools(&agentosv1.DriverTools{UseOnlyTheseTools: []string{"radar"}}):             `has no tool "radar". Its tools are: forecast, send_alert`,
		{Name: "snow", Kind: &agentosv1.ToolSpec_Driver{Driver: &agentosv1.DriverTools{}}}:     `there is no tool driver "snow" in nexalware.toml; its tool drivers are: weather`,
		weatherTools(&agentosv1.DriverTools{AskBeforeUsing: []string{"forecast", "forecast"}}): "repeated",
	} {
		agent := agentSpec("worker")
		agent.Tools = append(agent.Tools, choice)
		out := drive(start(t, t.Context(), h, agent, "hi"), nil)
		if out.err == nil || !strings.Contains(out.err.Error(), want) {
			t.Errorf("%v: %v", choice, out.err)
		}
	}

	owner := newHarness(t, say("unused"), say("unused"))
	withToolDriver(t, owner, tools.Settings{Permissions: tools.PermissionSettings{Never: []string{"messages"}}})
	agent := agentSpec("worker")
	agent.Tools = append(agent.Tools, weatherTools(&agentosv1.DriverTools{}))
	if out := drive(start(t, t.Context(), owner, agent, "hi"), nil); out.err == nil || !strings.Contains(out.err.Error(), "touches messages, which the owner does not allow") {
		t.Errorf("owner's never: %v", out.err)
	}
}
