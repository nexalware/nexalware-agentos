package memory

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sync/atomic"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/storage"
)

// Defaults and bounds of the [memory] section.
const (
	moduleName     = "memory"
	defaultPath    = ".nexalware/agentos.db"
	defaultURLEnv  = "MEMORY_DATABASE_URL"
	defaultKeep    = 1_000
	minKeep        = 10
	maxKeep        = 100_000
	maxThreadBytes = 256
)

var agentPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// ErrOff is returned by Use when the owner turned memory off.
var ErrOff = storage.ErrOff

// Settings is the [memory] section of nexalware.toml.
//
// Fields:
//
//	Store: sqlite (default), postgres, or none.
//	Path: The SQLite file; default .nexalware/agentos.db.
//	URLEnv: The name of the .env variable holding the Postgres address; default MEMORY_DATABASE_URL.
//	MaxMessagesPerThread: The newest messages kept per thread; default 1000.
type Settings struct {
	Store                string `toml:"store"`
	Path                 string `toml:"path"`
	URLEnv               string `toml:"database_address_in_env"`
	MaxMessagesPerThread int    `toml:"max_messages_per_thread"`
}

// Module is the memory feature of the engine: it opens the owner's store and serves ForgetThread.
type Module struct {
	holder *storage.Holder
	keep   atomic.Int64
	log    atomic.Pointer[slog.Logger]
}

// NewModule creates the memory module.
func NewModule() *Module {
	m := &Module{}
	m.log.Store(slog.New(slog.DiscardHandler))
	m.holder = storage.NewHolder(moduleName, prepare, m.log.Load)
	m.keep.Store(defaultKeep)
	return m
}

// Name returns "memory", which is also its nexalware.toml section.
func (m *Module) Name() string {
	return moduleName
}

// Renamed lists the [memory] settings that got plainer names.
func (m *Module) Renamed() map[string]string {
	return map[string]string{"url_env": "database_address_in_env"}
}

// Settings returns an empty [memory] section to decode into.
func (m *Module) Settings() any {
	return &Settings{}
}

// Start applies the settings; the store opens when an agent first needs it, so no file or connection
// exists until memory is used.
func (m *Module) Start(_ context.Context, env kernel.Env) error {
	return m.Reload(env)
}

// Reload applies new settings; runs already using the old store finish with it.
func (m *Module) Reload(env kernel.Env) error {
	s, _ := env.Settings.(*Settings)
	if s == nil {
		s = &Settings{}
	}
	keep := s.MaxMessagesPerThread
	if keep == 0 {
		keep = defaultKeep
	}
	if keep < minKeep || keep > maxKeep {
		return fmt.Errorf("memory.max_messages_per_thread must be between %d and %d", minKeep, maxKeep)
	}
	cfg, err := storage.Resolve(moduleName, s.Store, s.Path, s.URLEnv, defaultPath, defaultURLEnv, env.Getenv, true)
	if err != nil {
		return err
	}
	if env.Log != nil {
		m.log.Store(env.Log)
	}
	m.keep.Store(int64(keep))
	m.holder.Configure(cfg)
	return nil
}

// Use returns the store for one run and a release to call when the run is done with it.
func (m *Module) Use(ctx context.Context) (*Store, func(), error) {
	db, release, err := m.holder.Use(ctx)
	if err != nil {
		return nil, nil, err
	}
	return &Store{db: db, keep: int(m.keep.Load())}, release, nil
}

// Register serves ForgetThread.
func (m *Module) Register(r *kernel.Registrar) {
	r.Engine(&rpc{module: m}, "ForgetThread")
}

// Health is degraded while the store cannot be reached.
func (m *Module) Health() kernel.Health {
	return m.holder.Health()
}

// Stop closes the store once open runs are done with it.
func (m *Module) Stop(context.Context) error {
	m.holder.Close()
	return nil
}

// CheckThread validates a thread id before it is used as a key.
func CheckThread(thread string) error {
	switch {
	case thread == "":
		return models.Fail(models.CodeInvalidRequest, "memory needs a thread: send labels.thread, e.g. the conversation's id")
	case len(thread) > maxThreadBytes:
		return models.Fail(models.CodeInvalidRequest, "thread must be at most %d bytes", maxThreadBytes)
	}
	return nil
}

// rpc serves ForgetThread.
type rpc struct {
	agentosv1.UnimplementedEngineServer
	module *Module
}

// ForgetThread deletes a thread's history, for one agent or every agent.
func (s *rpc) ForgetThread(ctx context.Context, req *agentosv1.ForgetThreadRequest) (*agentosv1.ForgetThreadResponse, error) {
	if err := CheckThread(req.GetThread()); err != nil {
		return nil, models.ToStatus(err)
	}
	if req.GetAgent() != "" && !agentPattern.MatchString(req.GetAgent()) {
		return nil, models.ToStatus(models.Fail(models.CodeInvalidRequest, "agent name must be 1-64 letters, digits, - or _"))
	}
	store, release, err := s.module.Use(ctx)
	if errors.Is(err, ErrOff) {
		return nil, models.ToStatus(models.Fail(models.CodeMemoryOff, "memory is turned off on this engine ([memory] store = \"none\"), so nothing is stored"))
	}
	if err != nil {
		return nil, models.ToStatus(models.Fail(models.CodeMemoryDown, "the memory store cannot be reached; try again shortly"))
	}
	defer release()
	deleted, err := store.Forget(ctx, req.GetAgent(), req.GetThread())
	if err != nil {
		s.module.log.Load().Error("forget failed", "error", err)
		return nil, models.ToStatus(models.Fail(models.CodeMemoryDown, "the memory store could not delete the thread; try again shortly"))
	}
	s.module.log.Load().Info("thread forgotten", "agent", req.GetAgent(), "messages_deleted", deleted)
	return &agentosv1.ForgetThreadResponse{MessagesDeleted: deleted}, nil
}
