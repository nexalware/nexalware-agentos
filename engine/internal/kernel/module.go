// Package kernel runs the engine's modules and drivers.
package kernel

import (
	"context"
	"log/slog"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/driverhost"
)

// Module is a feature compiled into the engine, such as models.
type Module interface {
	Name() string
	Settings() any
	Start(ctx context.Context, env Env) error
	Reload(env Env) error
	Register(r *Registrar)
	Health() Health
	Stop(ctx context.Context) error
}

// StatusFiller is a module that adds its own details to the engine's Status reply.
type StatusFiller interface {
	FillStatus(res *agentosv1.StatusResponse)
}

// Settler is a module that may still be applying a change, such as a driver's models joining routing.
type Settler interface {
	Settled() bool
}

// Renamer is a module whose settings got plainer names. Renamed maps each old name in its section
// to the new one; the old names keep working, and the engine logs one line naming the new one.
type Renamer interface {
	Renamed() map[string]string
}

// DriverUser is a module that serves drivers of some kinds, as models serves "model" drivers.
type DriverUser interface {
	DriverKinds() []string
}

// Env is what a module receives on Start and Reload.
//
// Fields:
//
//	Settings: The module's nexalware.toml section, decoded into the pointer its Settings method returned.
//	Getenv: Reads a variable; the engine's own environment wins over .env.
//	Log: A logger labelled with the module's name.
//	Watch: Adds a file whose changes trigger a reload, such as a catalog.
//	Drivers: The drivers of the kinds the module serves, sorted by name; each may be down.
type Env struct {
	Settings any
	Getenv   func(string) string
	Log      *slog.Logger
	Watch    func(path string)
	Drivers  []*driverhost.Driver
}

// State is a module's condition.
type State string

// Module states.
const (
	Ready    State = "ready"
	Degraded State = "degraded"
	Failed   State = "failed"
)

// Health is a module's state with the reason when it is not ready.
type Health struct {
	State  State
	Reason string
}
