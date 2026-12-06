package agents

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/actions"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/memory"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/tools"
)

const (
	moduleName     = "agents"
	defaultMaxRuns = 256
	maxMaxRuns     = 10_000
)

// Settings is the [agents] section of nexalware.toml.
//
// Fields:
//
//	MaxRuns: How many agents may be open at once; more are refused as busy, never slowed down.
//	CrewAgents: The most crew agents any agent may run at once; 0 turns crew agents off; unset leaves it to each agent.
type Settings struct {
	MaxRuns    int  `toml:"most_agents_at_once"`
	CrewAgents *int `toml:"crew_agents"`
}

// Module is the agents feature of the engine; it uses the models module for every model call and the
// memory module, when given, for thread histories.
type Module struct {
	service    func() *models.Service
	memory     *memory.Module
	actions    *actions.Module
	toolbox    *tools.Module
	limit      atomic.Int64
	crewAgents atomic.Int64
	running    atomic.Int64
	log        atomic.Pointer[slog.Logger]
}

// NewModule creates the agents module on top of a models module, with optional memory, action log and
// toolbox modules; without an action log, sensitive tools are refused, and without a toolbox the
// owner's rules are the defaults.
func NewModule(m *models.Module, mem *memory.Module, log *actions.Module, box *tools.Module) *Module {
	a := &Module{service: m.Service, memory: mem, actions: log, toolbox: box}
	a.limit.Store(defaultMaxRuns)
	a.crewAgents.Store(-1)
	a.log.Store(slog.New(slog.DiscardHandler))
	return a
}

// Name returns "agents", which is also its nexalware.toml section.
func (m *Module) Name() string {
	return moduleName
}

// Renamed lists the [agents] settings that got plainer names.
func (m *Module) Renamed() map[string]string {
	return map[string]string{"max_runs": "most_agents_at_once", "helpers": "crew_agents"}
}

// Settings returns an empty [agents] section to decode into.
func (m *Module) Settings() any {
	return &Settings{}
}

// Start applies the settings.
func (m *Module) Start(_ context.Context, env kernel.Env) error {
	return m.Reload(env)
}

// Reload applies new settings; open runs are not affected.
func (m *Module) Reload(env kernel.Env) error {
	s, _ := env.Settings.(*Settings)
	limit := defaultMaxRuns
	if s != nil && s.MaxRuns != 0 {
		limit = s.MaxRuns
	}
	if limit < 1 || limit > maxMaxRuns {
		return fmt.Errorf("agents.most_agents_at_once must be between 1 and %d", maxMaxRuns)
	}
	crewAgents := -1
	if s != nil && s.CrewAgents != nil {
		crewAgents = *s.CrewAgents
		if crewAgents < 0 || crewAgents > maxCrewAgents {
			return fmt.Errorf("agents.crew_agents must be between 0 and %d", maxCrewAgents)
		}
	}
	m.limit.Store(int64(limit))
	m.crewAgents.Store(int64(crewAgents))
	if env.Log != nil {
		m.log.Store(env.Log)
	}
	return nil
}

// Register serves RunAgent.
func (m *Module) Register(r *kernel.Registrar) {
	r.Engine(&rpc{module: m}, "RunAgent")
}

// Health is ready once the models module is.
func (m *Module) Health() kernel.Health {
	return kernel.Health{State: kernel.Ready}
}

// Stop has nothing to release; open runs end with their streams.
func (m *Module) Stop(context.Context) error {
	return nil
}

// acquire takes a run slot, or reports that the engine is busy.
func (m *Module) acquire() bool {
	if m.running.Add(1) > m.limit.Load() {
		m.running.Add(-1)
		return false
	}
	return true
}

// release gives a run slot back.
func (m *Module) release() {
	m.running.Add(-1)
}
