// Package actions keeps the permanent log of every call to a sensitive tool, written before it runs.
package actions

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/storage"
)

// Status is where an action stands.
type Status string

// Statuses, as stored.
const (
	Refused          Status = "refused"
	AwaitingApproval Status = "awaiting_approval"
	Rejected         Status = "rejected"
	Expired          Status = "expired"
	Running          Status = "running"
	Done             Status = "done"
	Failed           Status = "failed"
	Unknown          Status = "unknown"
)

// Time limits after which an action left open by a stopped engine is closed by the sweep.
const (
	staleRunning  = 5 * time.Minute
	staleAwaiting = 62 * time.Minute
	maxOutput     = 16 << 10
)

// ErrNotFound means no action has the id.
var ErrNotFound = errors.New("no action has this id")

// ErrSettled means the action's outcome is already recorded and cannot change.
var ErrSettled = errors.New("this action's outcome is already recorded")

// Action is one record of the log.
//
// Fields:
//
//	Effects: Effect names, such as "money".
//	Amount: The tool's amount argument; nil when it has none.
//	Times are Unix milliseconds; 0 when the step has not happened.
type Action struct {
	ID             string
	RunID          string
	Agent          string
	Tool           string
	Arguments      string
	ArgumentsHash  string
	Effects        []string
	Amount         *float64
	User           string
	Thread         string
	IdempotencyKey string
	Repeat         bool
	Status         Status
	Reason         string
	Approver       string
	CreatedMS      int64
	DecidedMS      int64
	StartedMS      int64
	FinishedMS     int64
	Output         string
	Error          string
	Resolved       bool
	ResolvedBy     string
	ResolutionNote string
	ResolvedMS     int64
}

// Change is one step of an action's life; empty fields leave the record as it is.
type Change struct {
	Status   Status
	Reason   string
	Approver string
	Output   string
	Error    string
}

// Filter selects actions to list; empty fields match everything.
type Filter struct {
	Statuses []Status
	Agent    string
	User     string
	Thread   string
	RunID    string
	Limit    int
	BeforeMS int64
}

const schema = `CREATE TABLE IF NOT EXISTS agentos_actions (
	id TEXT PRIMARY KEY,
	run_id TEXT NOT NULL,
	agent TEXT NOT NULL,
	tool TEXT NOT NULL,
	arguments TEXT NOT NULL,
	arguments_sha256 TEXT NOT NULL,
	effects TEXT NOT NULL,
	amount DOUBLE PRECISION,
	user_id TEXT NOT NULL,
	thread TEXT NOT NULL,
	idempotency_key TEXT NOT NULL,
	repeated INTEGER NOT NULL,
	status TEXT NOT NULL,
	reason TEXT NOT NULL,
	approver TEXT NOT NULL,
	created_ms BIGINT NOT NULL,
	decided_ms BIGINT NOT NULL,
	started_ms BIGINT NOT NULL,
	finished_ms BIGINT NOT NULL,
	output TEXT NOT NULL,
	error TEXT NOT NULL,
	resolved INTEGER NOT NULL,
	resolved_by TEXT NOT NULL,
	resolution_note TEXT NOT NULL,
	resolved_ms BIGINT NOT NULL
)`

var indexes = []string{
	`CREATE INDEX IF NOT EXISTS agentos_actions_status ON agentos_actions (status, created_ms)`,
	`CREATE INDEX IF NOT EXISTS agentos_actions_run ON agentos_actions (run_id)`,
	`CREATE INDEX IF NOT EXISTS agentos_actions_created ON agentos_actions (created_ms)`,
}

const columns = `id, run_id, agent, tool, arguments, arguments_sha256, effects, amount, user_id, thread,
	idempotency_key, repeated, status, reason, approver, created_ms, decided_ms, started_ms, finished_ms,
	output, error, resolved, resolved_by, resolution_note, resolved_ms`

// prepare creates the table and its indexes when missing.
func prepare(ctx context.Context, db *storage.DB) error {
	for _, q := range append([]string{schema}, indexes...) {
		if _, err := db.SQL.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("prepare the action log: %w", err)
		}
	}
	return nil
}

// Log reads and writes the action log.
type Log struct {
	db  *storage.DB
	now func() time.Time
}

// Create writes a new action; nothing sensitive happens unless this succeeds.
func (l *Log) Create(ctx context.Context, a Action) error {
	_, err := l.db.SQL.ExecContext(ctx, l.db.Q(`INSERT INTO agentos_actions (`+columns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`),
		a.ID, a.RunID, a.Agent, a.Tool, a.Arguments, a.ArgumentsHash, strings.Join(a.Effects, ","), a.Amount,
		a.User, a.Thread, a.IdempotencyKey, flag(a.Repeat), string(a.Status), a.Reason, a.Approver,
		a.CreatedMS, a.DecidedMS, a.StartedMS, a.FinishedMS, clip(a.Output), a.Error,
		flag(a.Resolved), a.ResolvedBy, a.ResolutionNote, a.ResolvedMS)
	if err != nil {
		return fmt.Errorf("record the action: %w", err)
	}
	return nil
}

// Move changes an action's status only if it is still in one of from, so every step is written once;
// it reports whether the record changed.
func (l *Log) Move(ctx context.Context, id string, from []Status, c Change) (bool, error) {
	now := l.now().UnixMilli()
	set := []string{"status = ?"}
	args := []any{string(c.Status)}
	if c.Reason != "" {
		set, args = append(set, "reason = ?"), append(args, c.Reason)
	}
	if c.Approver != "" {
		set, args = append(set, "approver = ?"), append(args, c.Approver)
	}
	switch c.Status {
	case Rejected, Expired:
		set, args = append(set, "decided_ms = ?"), append(args, now)
	case Running:
		set, args = append(set, "started_ms = ?"), append(args, now)
		if c.Approver != "" {
			set, args = append(set, "decided_ms = ?"), append(args, now)
		}
	case Done, Failed, Unknown:
		set, args = append(set, "finished_ms = ?", "output = ?", "error = ?"), append(args, now, clip(c.Output), c.Error)
	}
	q := `UPDATE agentos_actions SET ` + strings.Join(set, ", ") + ` WHERE id = ? AND status IN (` + marks(len(from)) + `)`
	args = append(args, id)
	for _, s := range from {
		args = append(args, string(s))
	}
	res, err := l.db.SQL.ExecContext(ctx, l.db.Q(q), args...)
	if err != nil {
		return false, fmt.Errorf("update the action: %w", err)
	}
	n, err := res.RowsAffected()
	return n == 1, err
}

// Resolve records the real outcome of a running or unknown action, once.
func (l *Log) Resolve(ctx context.Context, id string, outcome Status, note, by, output, failure string) (Action, error) {
	if outcome != Done && outcome != Failed {
		return Action{}, errors.New("outcome must be done or failed")
	}
	now := l.now().UnixMilli()
	res, err := l.db.SQL.ExecContext(ctx, l.db.Q(`UPDATE agentos_actions
		SET status = ?, resolved = 1, resolved_by = ?, resolution_note = ?, resolved_ms = ?,
			finished_ms = CASE WHEN finished_ms = 0 THEN ? ELSE finished_ms END,
			output = CASE WHEN ? <> '' THEN ? ELSE output END,
			error = CASE WHEN ? <> '' THEN ? ELSE error END
		WHERE id = ? AND resolved = 0 AND status IN (?, ?)`),
		string(outcome), by, note, now, now, output, clip(output), failure, failure, id, string(Running), string(Unknown))
	if err != nil {
		return Action{}, fmt.Errorf("resolve the action: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		if _, err := l.Get(ctx, id); err != nil {
			return Action{}, err
		}
		return Action{}, ErrSettled
	}
	return l.Get(ctx, id)
}

// Sweep closes actions left open by an engine that stopped: running ones become unknown and
// waiting ones expire.
func (l *Log) Sweep(ctx context.Context) error {
	now := l.now()
	_, err := l.db.SQL.ExecContext(ctx, l.db.Q(`UPDATE agentos_actions SET status = ?, reason = ?, finished_ms = ?
		WHERE status = ? AND started_ms < ?`),
		string(Unknown), "the engine stopped while the action was running; check whether it happened",
		now.UnixMilli(), string(Running), now.Add(-staleRunning).UnixMilli())
	if err != nil {
		return fmt.Errorf("sweep the action log: %w", err)
	}
	_, err = l.db.SQL.ExecContext(ctx, l.db.Q(`UPDATE agentos_actions SET status = ?, reason = ?, decided_ms = ?
		WHERE status = ? AND created_ms < ?`),
		string(Expired), "the engine stopped while waiting for approval; nothing was done",
		now.UnixMilli(), string(AwaitingApproval), now.Add(-staleAwaiting).UnixMilli())
	if err != nil {
		return fmt.Errorf("sweep the action log: %w", err)
	}
	return nil
}

// Get returns one action.
func (l *Log) Get(ctx context.Context, id string) (Action, error) {
	rows, err := l.db.SQL.QueryContext(ctx, l.db.Q(`SELECT `+columns+` FROM agentos_actions WHERE id = ?`), id)
	if err != nil {
		return Action{}, fmt.Errorf("read the action: %w", err)
	}
	found, err := scan(rows)
	if err != nil {
		return Action{}, err
	}
	if len(found) == 0 {
		return Action{}, ErrNotFound
	}
	return found[0], nil
}

// List returns matching actions, unknown ones first, then newest first.
func (l *Log) List(ctx context.Context, f Filter) ([]Action, error) {
	var where []string
	var args []any
	if len(f.Statuses) > 0 {
		where = append(where, "status IN ("+marks(len(f.Statuses))+")")
		for _, s := range f.Statuses {
			args = append(args, string(s))
		}
	}
	for column, value := range map[string]string{"agent": f.Agent, "user_id": f.User, "thread": f.Thread, "run_id": f.RunID} {
		if value != "" {
			where, args = append(where, column+" = ?"), append(args, value)
		}
	}
	if f.BeforeMS > 0 {
		where, args = append(where, "created_ms < ?"), append(args, f.BeforeMS)
	}
	q := `SELECT ` + columns + ` FROM agentos_actions`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	q += ` ORDER BY CASE WHEN status = 'unknown' THEN 0 ELSE 1 END, created_ms DESC, id LIMIT ?`
	args = append(args, f.Limit)
	rows, err := l.db.SQL.QueryContext(ctx, l.db.Q(q), args...)
	if err != nil {
		return nil, fmt.Errorf("list actions: %w", err)
	}
	return scan(rows)
}

// scan reads action rows.
func scan(rows *sql.Rows) ([]Action, error) {
	defer rows.Close()
	var found []Action
	for rows.Next() {
		var a Action
		var effects, status string
		var amount sql.NullFloat64
		var repeat, resolved int
		if err := rows.Scan(&a.ID, &a.RunID, &a.Agent, &a.Tool, &a.Arguments, &a.ArgumentsHash, &effects, &amount,
			&a.User, &a.Thread, &a.IdempotencyKey, &repeat, &status, &a.Reason, &a.Approver,
			&a.CreatedMS, &a.DecidedMS, &a.StartedMS, &a.FinishedMS, &a.Output, &a.Error,
			&resolved, &a.ResolvedBy, &a.ResolutionNote, &a.ResolvedMS); err != nil {
			return nil, fmt.Errorf("read the action log: %w", err)
		}
		if effects != "" {
			a.Effects = strings.Split(effects, ",")
		}
		if amount.Valid {
			a.Amount = &amount.Float64
		}
		a.Status, a.Repeat, a.Resolved = Status(status), repeat == 1, resolved == 1
		found = append(found, a)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the action log: %w", err)
	}
	return found, nil
}

// marks returns n comma-separated placeholders.
func marks(n int) string {
	return strings.TrimSuffix(strings.Repeat("?, ", n), ", ")
}

// flag stores a bool as 0 or 1, which both databases accept.
func flag(b bool) int {
	if b {
		return 1
	}
	return 0
}

// clip keeps at most maxOutput bytes, on a character boundary.
func clip(s string) string {
	if len(s) <= maxOutput {
		return s
	}
	cut := maxOutput
	for cut > 0 && (s[cut]&0xC0) == 0x80 {
		cut--
	}
	return s[:cut]
}
