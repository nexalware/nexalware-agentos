// Package memory keeps each agent's conversation history per thread, in the store the owner chooses.
package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/storage"
)

// Store kinds.
const (
	StoreSQLite   = storage.SQLite
	StorePostgres = storage.Postgres
	StoreNone     = storage.None
)

// loadLimit is how many of a thread's newest messages are read for one run.
const loadLimit = 2_000

// imageNote stands in for an image, which memory does not keep.
const imageNote = "[An image was shared here; images are not kept in memory.]"

// Store saves and loads thread histories in the owner's database.
//
// Fields:
//
//	keep: The newest messages kept per thread; older ones are deleted when new ones are saved.
type Store struct {
	db   *storage.DB
	keep int
}

// record is one message as stored: text only, never image bytes.
//
// Fields:
//
//	Calls: The assistant's tool calls.
//	CallID: For a tool result, the call it answers.
type record struct {
	Role    models.Role `json:"role"`
	Text    string      `json:"text,omitempty"`
	Calls   []call      `json:"calls,omitempty"`
	CallID  string      `json:"call_id,omitempty"`
	IsError bool        `json:"is_error,omitempty"`
}

// call is one stored tool call.
type call struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

const schema = `CREATE TABLE IF NOT EXISTS agentos_memory (
	agent TEXT NOT NULL,
	thread TEXT NOT NULL,
	seq BIGINT NOT NULL,
	message TEXT NOT NULL,
	created_ms BIGINT NOT NULL,
	PRIMARY KEY (agent, thread, seq)
)`

const servicesSchema = `CREATE TABLE IF NOT EXISTS agentos_memory_services (
	agent TEXT NOT NULL,
	thread TEXT NOT NULL,
	services TEXT NOT NULL,
	PRIMARY KEY (agent, thread)
)`

const toolsSchema = `CREATE TABLE IF NOT EXISTS agentos_memory_tools (
	agent TEXT NOT NULL,
	thread TEXT NOT NULL,
	tools TEXT NOT NULL,
	PRIMARY KEY (agent, thread)
)`

const plansSchema = `CREATE TABLE IF NOT EXISTS agentos_plans (
	agent TEXT NOT NULL,
	thread TEXT NOT NULL,
	plan TEXT NOT NULL,
	updated_ms BIGINT NOT NULL,
	PRIMARY KEY (agent, thread)
)`

// prepare creates the memory tables when they are missing.
func prepare(ctx context.Context, db *storage.DB) error {
	for _, q := range []string{schema, servicesSchema, toolsSchema, shortenedSchema, plansSchema} {
		if _, err := db.SQL.ExecContext(ctx, q); err != nil {
			return fmt.Errorf("prepare the memory table: %w", err)
		}
	}
	return nil
}

// Services returns the services the thread's last run had; false when none were kept.
func (s *Store) Services(ctx context.Context, agent, thread string) ([]string, bool, error) {
	var raw string
	err := s.db.SQL.QueryRowContext(ctx, s.db.Q(
		`SELECT services FROM agentos_memory_services WHERE agent = ? AND thread = ?`), agent, thread).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("memory: services: %w", err)
	}
	var names []string
	if err := json.Unmarshal([]byte(raw), &names); err != nil {
		return nil, false, fmt.Errorf("memory: services: %w", err)
	}
	return names, true, nil
}

// KeepServices remembers the services a thread's run had.
func (s *Store) KeepServices(ctx context.Context, agent, thread string, names []string) error {
	raw, err := json.Marshal(names)
	if err != nil {
		return fmt.Errorf("memory: services: %w", err)
	}
	if _, err := s.db.SQL.ExecContext(ctx, s.db.Q(`INSERT INTO agentos_memory_services (agent, thread, services) VALUES (?, ?, ?)
		ON CONFLICT (agent, thread) DO UPDATE SET services = excluded.services`), agent, thread, string(raw)); err != nil {
		return fmt.Errorf("memory: services: %w", err)
	}
	return nil
}

// Tools is what the thread's last run had from its services, in the order it was sent.
//
// Fields:
//
//	Ready: The most-used tools, which may be left out when the request is too big.
//	Loaded: Tools picked, found or used.
type Tools struct {
	Ready  []string `json:"ready,omitempty"`
	Loaded []string `json:"loaded,omitempty"`
}

// Tools returns the tools the thread's last run had; none when none were kept.
func (s *Store) Tools(ctx context.Context, agent, thread string) (Tools, error) {
	var raw string
	var kept Tools
	err := s.db.SQL.QueryRowContext(ctx, s.db.Q(
		`SELECT tools FROM agentos_memory_tools WHERE agent = ? AND thread = ?`), agent, thread).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return kept, nil
	}
	if err == nil {
		err = json.Unmarshal([]byte(raw), &kept)
	}
	if err != nil {
		return Tools{}, fmt.Errorf("memory: tools: %w", err)
	}
	return kept, nil
}

// KeepTools remembers the tools a thread's run had.
func (s *Store) KeepTools(ctx context.Context, agent, thread string, kept Tools) error {
	raw, err := json.Marshal(kept)
	if err != nil {
		return fmt.Errorf("memory: tools: %w", err)
	}
	if _, err := s.db.SQL.ExecContext(ctx, s.db.Q(`INSERT INTO agentos_memory_tools (agent, thread, tools) VALUES (?, ?, ?)
		ON CONFLICT (agent, thread) DO UPDATE SET tools = excluded.tools`), agent, thread, string(raw)); err != nil {
		return fmt.Errorf("memory: tools: %w", err)
	}
	return nil
}

// Plan returns the thread's unfinished plan as it was saved; nil when there is none.
func (s *Store) Plan(ctx context.Context, agent, thread string) ([]byte, error) {
	var raw string
	err := s.db.SQL.QueryRowContext(ctx, s.db.Q(`SELECT plan FROM agentos_plans WHERE agent = ? AND thread = ?`), agent, thread).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("memory: plan: %w", err)
	}
	return []byte(raw), nil
}

// KeepPlan saves the thread's plan in place of the one before; an empty plan deletes it.
func (s *Store) KeepPlan(ctx context.Context, agent, thread string, plan []byte) error {
	query, args := `DELETE FROM agentos_plans WHERE agent = ? AND thread = ?`, []any{agent, thread}
	if len(plan) > 0 {
		query = `INSERT INTO agentos_plans (agent, thread, plan, updated_ms) VALUES (?, ?, ?, ?)
			ON CONFLICT (agent, thread) DO UPDATE SET plan = excluded.plan, updated_ms = excluded.updated_ms`
		args = append(args, string(plan), time.Now().UnixMilli())
	}
	if _, err := s.db.SQL.ExecContext(ctx, s.db.Q(query), args...); err != nil {
		return fmt.Errorf("memory: plan: %w", err)
	}
	return nil
}

// Load returns a thread's newest messages with their ids, oldest first, starting at a message from the user.
func (s *Store) Load(ctx context.Context, agent, thread string) ([]models.Message, []int64, error) {
	rows, err := s.db.SQL.QueryContext(ctx, s.db.Q(
		`SELECT seq, message FROM agentos_memory WHERE agent = ? AND thread = ? ORDER BY seq DESC LIMIT ?`),
		agent, thread, loadLimit)
	if err != nil {
		return nil, nil, fmt.Errorf("memory: load: %w", err)
	}
	defer rows.Close()
	var history []models.Message
	var ids []int64
	for rows.Next() {
		var id int64
		var raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return nil, nil, fmt.Errorf("memory: load: %w", err)
		}
		var rec record
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return nil, nil, fmt.Errorf("memory: a stored message cannot be read: %w", err)
		}
		history, ids = append(history, rec.message()), append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, fmt.Errorf("memory: load: %w", err)
	}
	slices.Reverse(history)
	slices.Reverse(ids)
	turns := fromFirstUserMessage(history)
	return turns, ids[len(ids)-len(turns):], nil
}

// Append saves a run's new messages after the thread's existing ones and deletes the oldest beyond keep.
func (s *Store) Append(ctx context.Context, agent, thread string, messages []models.Message) error {
	if len(messages) == 0 {
		return nil
	}
	tx, err := s.db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("memory: save: %w", err)
	}
	defer tx.Rollback()
	if s.db.Postgres {
		if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1 || '/' || $2, 0))`, agent, thread); err != nil {
			return fmt.Errorf("memory: save: %w", err)
		}
	}
	var last int64
	if err := tx.QueryRowContext(ctx, s.db.Q(
		`SELECT COALESCE(MAX(seq), 0) FROM agentos_memory WHERE agent = ? AND thread = ?`), agent, thread).Scan(&last); err != nil {
		return fmt.Errorf("memory: save: %w", err)
	}
	now := time.Now().UnixMilli()
	insert := s.db.Q(`INSERT INTO agentos_memory (agent, thread, seq, message, created_ms) VALUES (?, ?, ?, ?, ?)`)
	for i, m := range messages {
		raw, err := json.Marshal(recordOf(m))
		if err != nil {
			return fmt.Errorf("memory: save: %w", err)
		}
		if _, err := tx.ExecContext(ctx, insert, agent, thread, last+int64(i)+1, string(raw), now); err != nil {
			return fmt.Errorf("memory: save: %w", err)
		}
	}
	newest := last + int64(len(messages))
	if _, err := tx.ExecContext(ctx, s.db.Q(
		`DELETE FROM agentos_memory WHERE agent = ? AND thread = ? AND seq <= ?`), agent, thread, newest-int64(s.keep)); err != nil {
		return fmt.Errorf("memory: save: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("memory: save: %w", err)
	}
	return nil
}

// Forget deletes a thread's history for one agent, or for every agent when agent is empty.
func (s *Store) Forget(ctx context.Context, agent, thread string) (int64, error) {
	where, args := ` WHERE thread = ?`, []any{thread}
	if agent != "" {
		where, args = where+` AND agent = ?`, append(args, agent)
	}
	tx, err := s.db.SQL.BeginTx(ctx, nil)
	if err != nil {
		return 0, fmt.Errorf("memory: forget: %w", err)
	}
	defer tx.Rollback()
	for _, table := range []string{"agentos_memory_services", "agentos_memory_tools", "agentos_memory_shortened", "agentos_plans"} {
		if _, err := tx.ExecContext(ctx, s.db.Q(`DELETE FROM `+table+where), args...); err != nil {
			return 0, fmt.Errorf("memory: forget: %w", err)
		}
	}
	res, err := tx.ExecContext(ctx, s.db.Q(`DELETE FROM agentos_memory`+where), args...)
	if err != nil {
		return 0, fmt.Errorf("memory: forget: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("memory: forget: %w", err)
	}
	return res.RowsAffected()
}

// recordOf converts a message for storage; images become a short note.
func recordOf(m models.Message) record {
	rec := record{Role: m.Role, CallID: m.ToolCallID, IsError: m.IsError}
	texts := make([]string, 0, len(m.Parts))
	for _, p := range m.Parts {
		if p.Image != nil {
			texts = append(texts, imageNote)
			continue
		}
		texts = append(texts, p.Text)
	}
	rec.Text = strings.Join(texts, "\n\n")
	for _, c := range m.ToolCalls {
		rec.Calls = append(rec.Calls, call{ID: c.ID, Name: c.Name, Arguments: c.Arguments})
	}
	return rec
}

// message converts a stored record back.
func (r record) message() models.Message {
	m := models.Message{Role: r.Role, Parts: []models.Part{{Text: r.Text}}, ToolCallID: r.CallID, IsError: r.IsError}
	for _, c := range r.Calls {
		m.ToolCalls = append(m.ToolCalls, models.ToolCall{ID: c.ID, Name: c.Name, Arguments: c.Arguments})
	}
	return m
}

// fromFirstUserMessage drops messages before the first user message, so a turn is never cut in half.
func fromFirstUserMessage(history []models.Message) []models.Message {
	for i, m := range history {
		if m.Role == models.RoleUser {
			return history[i:]
		}
	}
	return nil
}

// Fit drops the oldest whole turns until the history is at most budget tokens, estimated from its size.
func Fit(history []models.Message, budget int64) []models.Message {
	sizes := make([]int64, len(history))
	var total int64
	for i, m := range history {
		sizes[i] = tokens(m)
		total += sizes[i]
	}
	start := 0
	for total > budget && start < len(history) {
		total -= sizes[start]
		start++
		for start < len(history) && history[start].Role != models.RoleUser {
			total -= sizes[start]
			start++
		}
	}
	return history[start:]
}

// tokens estimates a message's size in tokens, as the router does.
func tokens(m models.Message) int64 {
	chars := len(m.Text())
	for _, c := range m.ToolCalls {
		chars += len(c.Name) + len(c.Arguments)
	}
	return int64(chars)/3 + 4
}
