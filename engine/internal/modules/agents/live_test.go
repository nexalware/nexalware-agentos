//go:build live

package agents

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/pelletier/go-toml/v2"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/test/bufconn"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
)

// liveTemperatures are what the weather tool reports, so the right answer is known.
var liveTemperatures = map[string]int{"lagos": 31, "nairobi": 22, "accra": 29}

// TestLiveCrewAgents checks which tool-calling models lead crew agents well: each runs a big task with three
// independent parts and a simple one. A model that passes may be marked features = ["tools", "crew_agents"].
func TestLiveCrewAgents(t *testing.T) {
	resolved, err := (&models.Settings{}).Resolve(os.Getenv)
	if err != nil {
		t.Fatal(err)
	}
	builtin, err := models.BuiltinCatalog()
	if err != nil {
		t.Fatal(err)
	}
	var seen []string
	for _, m := range builtin.Chat {
		prefix, _, _ := strings.Cut(m.Model, "/")
		configured := slices.ContainsFunc(resolved.Providers, func(p models.ProviderConfig) bool { return p.Name == prefix })
		if !m.Has(models.FeatureTools) || slices.Contains(seen, m.Model) || !configured {
			continue
		}
		seen = append(seen, m.Model)
		t.Run(m.Model, func(t *testing.T) {
			client := liveClient(t, liveCatalog(t, builtin, m.Model))
			t.Run("leads crew agents", func(t *testing.T) { liveLeads(t, client, m.Model) })
			t.Run("simple task", func(t *testing.T) { liveSimpleTask(t, client, m.Model) })
			t.Run("own choice", func(t *testing.T) { liveOwnChoice(t, client, m.Model) })
		})
	}
}

// liveCatalog writes the built-in catalog with only the model under test marked as able to lead crew agents.
func liveCatalog(t *testing.T, builtin *models.Catalog, model string) string {
	t.Helper()
	chat := slices.Clone(builtin.Chat)
	for i := range chat {
		chat[i].Features = slices.DeleteFunc(slices.Clone(chat[i].Features), func(f string) bool { return f == models.FeatureCrewAgents })
		if chat[i].Model == model {
			chat[i].Features = append(chat[i].Features, models.FeatureCrewAgents)
		}
	}
	data, err := toml.Marshal(struct {
		Chat          []models.ChatModel  `toml:"chat"`
		Transcription []models.AudioModel `toml:"transcription"`
		Speech        []models.AudioModel `toml:"speech"`
	}{chat, builtin.Transcription, builtin.Speech})
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "catalog.toml")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// liveClient starts the real models module on a catalog and serves RunAgent in memory.
func liveClient(t *testing.T, catalog string) agentosv1.EngineClient {
	t.Helper()
	log := slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn}))
	m := models.NewModule()
	env := kernel.Env{Settings: &models.Settings{Catalog: catalog}, Getenv: os.Getenv, Log: log, Watch: func(string) {}}
	if err := m.Start(t.Context(), env); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = m.Stop(context.Background()) })
	a := NewModule(m, nil, nil, nil)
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

// liveRun runs one agent on a question with a slow weather tool.
func liveRun(t *testing.T, client agentosv1.EngineClient, model, question string) (outcome, time.Duration) {
	t.Helper()
	timeout, maxCost, maxSteps := 240.0, 0.50, int32(16)
	spec := agentSpec("analyst", "weather")
	spec.Model = model
	spec.Instructions = "You are a careful analyst. Use the weather tool for every temperature; never guess."
	spec.Limits = &agentosv1.AgentLimits{TimeoutSeconds: &timeout, MaxCostUsd: &maxCost, MaxSteps: &maxSteps}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Minute)
	defer cancel()
	stream, err := client.RunAgent(ctx)
	if err != nil {
		t.Fatal(err)
	}
	err = stream.Send(&agentosv1.AgentClientMessage{Message: &agentosv1.AgentClientMessage_Start{Start: &agentosv1.StartRun{
		Agent: spec,
		Input: &agentosv1.Message{Role: agentosv1.Role_ROLE_USER, Content: []*agentosv1.ContentPart{{Part: &agentosv1.ContentPart_Text{Text: question}}}},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	began := time.Now()
	out := drive(stream, map[string]toolFunc{"weather": liveWeather})
	return out, time.Since(began)
}

// liveWeather answers slowly, as a real service would, so crew agents overlap.
func liveWeather(arguments string) (string, error) {
	var in struct {
		City string `json:"city"`
	}
	if err := json.Unmarshal([]byte(arguments), &in); err != nil {
		return "", err
	}
	time.Sleep(time.Second)
	temp, ok := liveTemperatures[strings.ToLower(strings.TrimSpace(strings.Split(in.City, ",")[0]))]
	if !ok {
		return "", fmt.Errorf("unknown city %q", in.City)
	}
	return fmt.Sprintf(`{"city":%q,"temp_c":%d}`, in.City, temp), nil
}

// liveLeads passes when the model, asked to use one crew agent per part, starts them together, collects
// every answer, keeps the user informed and combines the answers correctly.
func liveLeads(t *testing.T, client agentosv1.EngineClient, model string) {
	out, took := liveRun(t, client, model,
		"Use a separate crew agent for each city: one finds the current temperature in Lagos, one in Nairobi and one in Accra. "+
			"Then tell me which city is warmest and by how much it beats the coolest.")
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
	t.Logf("crew agents=%d completed=%d steps=%d updates=%q cost=$%.4f took=%s answer=%q",
		len(c.GetCrewAgents()), completed, c.GetSteps(), c.GetUpdates(), c.GetCostUsd(), took.Round(time.Second), c.GetText())
	switch {
	case len(c.GetCrewAgents()) != 3:
		t.Errorf("started %d crew agents; want one per city", len(c.GetCrewAgents()))
	case completed != 3:
		t.Errorf("only %d of 3 crew agents finished", completed)
	}
	if !strings.Contains(c.GetText(), "Lagos") || !strings.Contains(c.GetText(), "9") {
		t.Errorf("the answer should name Lagos as warmest, 9C above Nairobi: %q", c.GetText())
	}
	if len(c.GetUpdates()) == 0 {
		t.Error("the user heard nothing while the crew agents worked")
	}
	if c.GetIncomplete() {
		t.Error("the run ran out of steps or time")
	}
}

// liveOwnChoice records, without judging, whether the model brings in crew agents by itself for parts it
// could also do with plain tool calls.
func liveOwnChoice(t *testing.T, client agentosv1.EngineClient, model string) {
	out, took := liveRun(t, client, model,
		"Research three cities separately: the current temperature in Lagos, in Nairobi and in Accra. "+
			"Then tell me which one is warmest and by how much it beats the coolest.")
	if out.err != nil || out.completed == nil {
		t.Fatalf("run failed: %v", out.err)
	}
	t.Logf("chose %d crew agents, steps=%d cost=$%.4f took=%s", len(out.completed.GetCrewAgents()), out.completed.GetSteps(),
		out.completed.GetCostUsd(), took.Round(time.Second))
}

// liveSimpleTask passes when the model answers a simple request itself, without crew agents.
func liveSimpleTask(t *testing.T, client agentosv1.EngineClient, model string) {
	out, _ := liveRun(t, client, model, "What is 12 times 12? Answer with the number only.")
	if out.err != nil || out.completed == nil {
		t.Fatalf("run failed: %v", out.err)
	}
	if n := len(out.completed.GetCrewAgents()); n != 0 {
		t.Errorf("started %d crew agents for a simple sum", n)
	}
	if !strings.Contains(out.completed.GetText(), "144") {
		t.Errorf("answer = %q", out.completed.GetText())
	}
}
