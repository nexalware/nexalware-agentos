package actions

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"time"

	agentosv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/v1"
	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/storage"
)

// Defaults and bounds of the [actions] section and its calls.
const (
	moduleName    = "actions"
	defaultPath   = ".nexalware/agentos.db"
	defaultURLEnv = "ACTIONS_DATABASE_URL"
	defaultList   = 50
	maxList       = 500
	maxNote       = 2 << 10
	maxText       = 256
)

// Settings is the [actions] section of nexalware.toml; the log cannot be turned off.
//
// Fields:
//
//	Store: sqlite (default) or postgres.
//	Path: The SQLite file; default .nexalware/agentos.db, shared with memory.
//	URLEnv: The name of the .env variable holding the Postgres address; default ACTIONS_DATABASE_URL.
type Settings struct {
	Store  string `toml:"store"`
	Path   string `toml:"path"`
	URLEnv string `toml:"database_address_in_env"`
}

// Module is the action log feature of the engine.
type Module struct {
	holder *storage.Holder
	log    atomic.Pointer[slog.Logger]
}

// NewModule creates the action log module; its database opens when first needed.
func NewModule() *Module {
	m := &Module{}
	m.log.Store(slog.New(slog.DiscardHandler))
	m.holder = storage.NewHolder(moduleName, func(ctx context.Context, db *storage.DB) error {
		if err := prepare(ctx, db); err != nil {
			return err
		}
		return (&Log{db: db, now: time.Now}).Sweep(ctx)
	}, m.log.Load)
	return m
}

// Name returns "actions", which is also its nexalware.toml section.
func (m *Module) Name() string {
	return moduleName
}

// Renamed lists the [actions] settings that got plainer names.
func (m *Module) Renamed() map[string]string {
	return map[string]string{"url_env": "database_address_in_env"}
}

// Settings returns an empty [actions] section to decode into.
func (m *Module) Settings() any {
	return &Settings{}
}

// Start applies the settings.
func (m *Module) Start(_ context.Context, env kernel.Env) error {
	return m.Reload(env)
}

// Reload applies new settings; runs already using the old database finish with it.
func (m *Module) Reload(env kernel.Env) error {
	s, _ := env.Settings.(*Settings)
	if s == nil {
		s = &Settings{}
	}
	cfg, err := storage.Resolve(moduleName, s.Store, s.Path, s.URLEnv, defaultPath, defaultURLEnv, env.Getenv, false)
	if err != nil {
		return err
	}
	if env.Log != nil {
		m.log.Store(env.Log)
	}
	m.holder.Configure(cfg)
	return nil
}

// Use returns the log for one run and a release to call when the run is done with it.
func (m *Module) Use(ctx context.Context) (*Log, func(), error) {
	db, release, err := m.holder.Use(ctx)
	if err != nil {
		return nil, nil, err
	}
	return &Log{db: db, now: time.Now}, release, nil
}

// Register serves the action log's calls.
func (m *Module) Register(r *kernel.Registrar) {
	r.Engine(&rpc{module: m}, "ListActions", "GetAction", "ResolveAction")
}

// Health is degraded while the log cannot be reached.
func (m *Module) Health() kernel.Health {
	return m.holder.Health()
}

// Stop closes the log once open runs are done with it.
func (m *Module) Stop(context.Context) error {
	m.holder.Close()
	return nil
}

// rpc serves the action log's calls.
type rpc struct {
	agentosv1.UnimplementedEngineServer
	module *Module
}

// open returns the log with its sweep done, or a status error.
func (s *rpc) open(ctx context.Context) (*Log, func(), error) {
	l, release, err := s.module.Use(ctx)
	if err != nil {
		return nil, nil, models.ToStatus(models.Fail(models.CodeActionsDown, "the action log cannot be reached; try again shortly"))
	}
	if err := l.Sweep(ctx); err != nil {
		s.module.log.Load().Warn("action log sweep failed", "error", err)
	}
	return l, release, nil
}

// ListActions lists recorded actions.
func (s *rpc) ListActions(ctx context.Context, req *agentosv1.ListActionsRequest) (*agentosv1.ListActionsResponse, error) {
	limit := int(req.GetLimit())
	if limit == 0 {
		limit = defaultList
	}
	if limit < 1 || limit > maxList {
		return nil, invalid("limit must be between 1 and %d", maxList)
	}
	f := Filter{Agent: req.GetAgent(), User: req.GetUser(), Thread: req.GetThread(), RunID: req.GetRunId(), Limit: limit, BeforeMS: req.GetBeforeMs()}
	for _, st := range req.GetStatuses() {
		name, ok := statusName[st]
		if !ok {
			return nil, invalid("unknown status %v", st)
		}
		f.Statuses = append(f.Statuses, name)
	}
	l, release, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	found, err := l.List(ctx, f)
	if err != nil {
		s.module.log.Load().Error("list actions failed", "error", err)
		return nil, models.ToStatus(models.Fail(models.CodeActionsDown, "the action log could not be read; try again shortly"))
	}
	res := &agentosv1.ListActionsResponse{}
	for _, a := range found {
		res.Actions = append(res.Actions, ToProto(a))
	}
	return res, nil
}

// GetAction returns one action.
func (s *rpc) GetAction(ctx context.Context, req *agentosv1.GetActionRequest) (*agentosv1.Action, error) {
	l, release, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	a, err := l.Get(ctx, req.GetActionId())
	if errors.Is(err, ErrNotFound) {
		return nil, models.ToStatus(models.Fail(models.CodeInvalidRequest, "no action has the id %q", req.GetActionId()))
	}
	if err != nil {
		return nil, models.ToStatus(models.Fail(models.CodeActionsDown, "the action log could not be read; try again shortly"))
	}
	return ToProto(a), nil
}

// ResolveAction records the real outcome of a running or unknown action, once.
func (s *rpc) ResolveAction(ctx context.Context, req *agentosv1.ResolveActionRequest) (*agentosv1.Action, error) {
	outcome, ok := map[agentosv1.ActionStatus]Status{
		agentosv1.ActionStatus_ACTION_STATUS_DONE:   Done,
		agentosv1.ActionStatus_ACTION_STATUS_FAILED: Failed,
	}[req.GetOutcome()]
	switch {
	case !ok:
		return nil, invalid("outcome must be DONE or FAILED")
	case strings.TrimSpace(req.GetResolvedBy()) == "" || len(req.GetResolvedBy()) > maxText:
		return nil, invalid("resolved_by is required: say who checked, at most %d bytes", maxText)
	case len(req.GetNote()) > maxNote:
		return nil, invalid("note must be at most %d bytes", maxNote)
	}
	l, release, err := s.open(ctx)
	if err != nil {
		return nil, err
	}
	defer release()
	a, err := l.Resolve(ctx, req.GetActionId(), outcome, req.GetNote(), req.GetResolvedBy(), req.GetOutputJson(), req.GetError())
	switch {
	case errors.Is(err, ErrNotFound):
		return nil, invalid("no action has the id %q", req.GetActionId())
	case errors.Is(err, ErrSettled):
		return nil, invalid("this action's outcome is already recorded and cannot change")
	case err != nil:
		s.module.log.Load().Error("resolve action failed", "action", req.GetActionId(), "error", err)
		return nil, models.ToStatus(models.Fail(models.CodeActionsDown, "the action log could not be written; try again shortly"))
	}
	s.module.log.Load().Info("action resolved", "action", a.ID, "status", string(a.Status), "resolved_by", a.ResolvedBy)
	return ToProto(a), nil
}

// invalid is a status for a bad request.
func invalid(format string, args ...any) error {
	return models.ToStatus(models.Fail(models.CodeInvalidRequest, format, args...))
}

var statusName = map[agentosv1.ActionStatus]Status{
	agentosv1.ActionStatus_ACTION_STATUS_REFUSED:           Refused,
	agentosv1.ActionStatus_ACTION_STATUS_AWAITING_APPROVAL: AwaitingApproval,
	agentosv1.ActionStatus_ACTION_STATUS_REJECTED:          Rejected,
	agentosv1.ActionStatus_ACTION_STATUS_EXPIRED:           Expired,
	agentosv1.ActionStatus_ACTION_STATUS_RUNNING:           Running,
	agentosv1.ActionStatus_ACTION_STATUS_DONE:              Done,
	agentosv1.ActionStatus_ACTION_STATUS_FAILED:            Failed,
	agentosv1.ActionStatus_ACTION_STATUS_UNKNOWN:           Unknown,
}

var effectName = map[string]agentosv1.Effect{
	"files":    agentosv1.Effect_EFFECT_FILES,
	"network":  agentosv1.Effect_EFFECT_NETWORK,
	"screen":   agentosv1.Effect_EFFECT_SCREEN,
	"commands": agentosv1.Effect_EFFECT_COMMANDS,
	"money":    agentosv1.Effect_EFFECT_MONEY,
	"messages": agentosv1.Effect_EFFECT_MESSAGES,
	"mcp":      agentosv1.Effect_EFFECT_MCP,
}

// EffectName names a protocol effect for storage, or "" for an unknown one.
func EffectName(e agentosv1.Effect) string {
	for name, value := range effectName {
		if value == e {
			return name
		}
	}
	return ""
}

// ToProto converts a record for the protocol.
func ToProto(a Action) *agentosv1.Action {
	p := &agentosv1.Action{
		ActionId: a.ID, RunId: a.RunID, Agent: a.Agent, Tool: a.Tool, ArgumentsJson: a.Arguments,
		ArgumentsSha256: a.ArgumentsHash, Amount: a.Amount, User: a.User, Thread: a.Thread,
		IdempotencyKey: a.IdempotencyKey, Repeat: a.Repeat, Reason: a.Reason, Approver: a.Approver,
		CreatedMs: a.CreatedMS, DecidedMs: a.DecidedMS, StartedMs: a.StartedMS, FinishedMs: a.FinishedMS,
		OutputJson: a.Output, Error: a.Error, Resolved: a.Resolved, ResolvedBy: a.ResolvedBy,
		ResolutionNote: a.ResolutionNote, ResolvedMs: a.ResolvedMS,
	}
	for e, name := range statusName {
		if name == a.Status {
			p.Status = e
		}
	}
	for _, name := range a.Effects {
		p.Effects = append(p.Effects, effectName[name])
	}
	return p
}
