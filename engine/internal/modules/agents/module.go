package agents

import (
	"context"
	"fmt"
	"log/slog"
	"sync/atomic"

	"github.com/nexalware/agentos/engine/internal/kernel"
	"github.com/nexalware/agentos/engine/internal/modules/actions"
	"github.com/nexalware/agentos/engine/internal/modules/memory"
	"github.com/nexalware/agentos/engine/internal/modules/models"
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
//	MaxRuns: How many runs may be open at once; more are refused as busy, never slowed down.
//	Helpers: The most helpers any agent may run at once; 0 turns helpers off; unset leaves it to each agent.
type Settings struct {
	MaxRuns int  `toml:"max_runs"`
	Helpers *int `toml:"helpers"`
}

// Module is the agents feature of the engine; it uses the models module for every model call and the
// memory module, when given, for thread histories.
type Module struct {
	service func() *models.Service
	memory  *memory.Module
	actions *actions.Module
	limit   atomic.Int64
	helpers atomic.Int64
	running atomic.Int64
	log     atomic.Pointer[slog.Logger]
}

// NewModule creates the agents module on top of a models module, with optional memory and action log
// modules; without an action log, sensitive tools are refused.
func NewModule(m *models.Module, mem *memory.Module, log *actions.Module) *Module {
	a := &Module{service: m.Service, memory: mem, actions: log}
	a.limit.Store(defaultMaxRuns)
	a.helpers.Store(-1)
	a.log.Store(slog.New(slog.DiscardHandler))
	return a
}

// Name returns "agents", which is also its nexalware.toml section.
func (m *Module) Name() string {
	return moduleName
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
		return fmt.Errorf("agents.max_runs must be between 1 and %d", maxMaxRuns)
	}
	helpers := -1
	if s != nil && s.Helpers != nil {
		helpers = *s.Helpers
		if helpers < 0 || helpers > maxHelpers {
			return fmt.Errorf("agents.helpers must be between 0 and %d", maxHelpers)
		}
	}
	m.limit.Store(int64(limit))
	m.helpers.Store(int64(helpers))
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
