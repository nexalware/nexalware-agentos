//go:build live

package agents

import (
	"context"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

// liveComputerBugs are three small programs, each with one bug, and the check each must pass.
var liveComputerBugs = map[string][2]string{
	"prices": {"def total(prices):\n    return sum(prices) - 1\n", "from src.prices import total\nassert total([1, 2, 3]) == 6\nprint('prices ok')\n"},
	"names":  {"def greet(name):\n    return 'Hello ' + name.lower()\n", "from src.names import greet\nassert greet('Ada') == 'Hello Ada'\nprint('names ok')\n"},
	"dates":  {"def is_leap(year):\n    return year % 4 == 0\n", "from src.dates import is_leap\nassert is_leap(2024) and not is_leap(1900) and is_leap(2000)\nprint('dates ok')\n"},
}

// TestLiveComputerCrewAgents checks that an agent with the computer splits a job among crew agents that
// share its folder and permissions, and that every part gets done.
func TestLiveComputerCrewAgents(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is needed for the checks")
	}
	folder := t.TempDir()
	for name, files := range liveComputerBugs {
		for path, content := range map[string]string{"src/" + name + ".py": files[0], "check_" + name + ".py": files[1]} {
			full := filepath.Join(folder, path)
			if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := os.WriteFile(filepath.Join(folder, "src", "__init__.py"), nil, 0o644); err != nil {
		t.Fatal(err)
	}

	client := liveComputerClient(t)
	timeout, maxCost, maxSteps := 480.0, 0.50, int32(30)
	spec := &agentosv1.AgentSpec{Name: "fixer", Model: models.AgentAlias, Instructions: "You fix small Python bugs. Be brief.",
		Limits: &agentosv1.AgentLimits{TimeoutSeconds: &timeout, MaxCostUsd: &maxCost, MaxSteps: &maxSteps},
		Tools:  []*agentosv1.ToolSpec{builtin("computer", nil)}}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Minute)
	defer cancel()
	stream, err := client.RunAgent(ctx)
	if err != nil {
		t.Fatal(err)
	}
	question := "There are three checks: check_prices.py, check_names.py and check_dates.py. Each fails because of one bug " +
		"in the matching file in src/. Use a separate crew agent for each check: each crew agent runs its check with python3, " +
		"fixes the bug in its own file in src/ and runs the check again. Then run all three checks yourself and tell me the result."
	if err := stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Start{Start: &agentosv1.StartRun{
		Agent: spec, Folder: folder,
		Input: &agentosv1.Message{Role: agentosv1.Role_ROLE_USER, Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: question}}}},
	}}}); err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	out, asked, _ := driveApproving(stream, approveAs("live"), receipt)
	if out.err != nil || out.completed == nil {
		t.Fatalf("run failed: %v", out.err)
	}
	c := out.completed
	completed := 0
	for _, h := range c.GetCrewAgents() {
		if h.GetOutcome() == agentosv1.CrewAgentOutcome_CREW_AGENT_OUTCOME_COMPLETED {
			completed++
		}
	}
	t.Logf("crew agents=%d completed=%d asked=%d steps=%d cost=$%.4f took=%s answer=%q", len(c.GetCrewAgents()), completed,
		len(asked), c.GetSteps(), c.GetCostUsd(), time.Since(began).Round(time.Second), c.GetText())
	if completed < 2 {
		t.Errorf("%d crew agents finished; the job was not shared out", completed)
	}
	for name := range liveComputerBugs {
		check := exec.Command("python3", "check_"+name+".py")
		check.Dir = folder
		if output, err := check.CombinedOutput(); err != nil {
			t.Errorf("check_%s.py still fails: %s", name, output)
		}
	}
	for _, a := range asked {
		t.Logf("asked: %s", a.GetAsks())
	}
}

// liveComputerClient serves RunAgent with real models, an action log and the toolbox.
func liveComputerClient(t *testing.T) agentosv1.EngineClient {
	t.Helper()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	m := models.NewModule()
	env := kernel.Env{Settings: &models.Settings{}, Getenv: os.Getenv, Log: log, Watch: func(string) {}}
	if err := m.Start(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	record := actions.NewModule()
	if err := record.Start(t.Context(), kernel.Env{Settings: &actions.Settings{Path: filepath.Join(t.TempDir(), "actions.db")}}); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = record.Stop(context.Background()) })
	box := tools.NewModule()
	box.SetDataDir(filepath.Join(t.TempDir(), ".nexalware"))
	a := NewModule(m, nil, record, box)
	a.log.Store(log)
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer()
	agentosv1.RegisterEngineServer(server, &rpc{module: a})
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)
	conn, err := grpc.NewClient("passthrough:///live",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return listener.DialContext(ctx) }),
		grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return agentosv1.NewEngineClient(conn)
}
