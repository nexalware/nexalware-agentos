package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/nexalware/nexalware-agentos/engine/internal/modules/models"
	"github.com/nexalware/nexalware-agentos/engine/internal/tidy"
)

// When and how old tool results are shortened, in estimated tokens and in characters.
const (
	longHistory   = 20_000
	worthwhile    = 5_000
	timesTheRest  = 2
	completeTurns = 3
	longResult    = 1_500
	shownOfResult = 600
)

// cacheLasts is how long providers are sure to have forgotten a conversation's text after its last message.
const cacheLasts = 10 * time.Minute

const shortenedSchema = `CREATE TABLE IF NOT EXISTS agentos_memory_shortened (
	agent TEXT NOT NULL,
	thread TEXT NOT NULL,
	upto BIGINT NOT NULL,
	PRIMARY KEY (agent, thread)
)`

// ShortenedUpTo returns the id of the last message whose tool result is sent short; 0 when none is.
func (s *Store) ShortenedUpTo(ctx context.Context, agent, thread string) (int64, error) {
	var upTo int64
	err := s.db.SQL.QueryRowContext(ctx, s.db.Q(`SELECT upto FROM agentos_memory_shortened WHERE agent = ? AND thread = ?`), agent, thread).Scan(&upTo)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("memory: shortened: %w", err)
	}
	return upTo, nil
}

// KeepShortenedUpTo remembers it, so the next run sends the same words and the provider's cache still holds.
func (s *Store) KeepShortenedUpTo(ctx context.Context, agent, thread string, upTo int64) error {
	if _, err := s.db.SQL.ExecContext(ctx, s.db.Q(`INSERT INTO agentos_memory_shortened (agent, thread, upto) VALUES (?, ?, ?)
		ON CONFLICT (agent, thread) DO UPDATE SET upto = excluded.upto`), agent, thread, upTo); err != nil {
		return fmt.Errorf("memory: shortened: %w", err)
	}
	return nil
}

// Rested reports whether the thread has been quiet so long that the provider reads it at full price anyway.
func (s *Store) Rested(ctx context.Context, agent, thread string) (bool, error) {
	var last sql.NullInt64
	if err := s.db.SQL.QueryRowContext(ctx, s.db.Q(`SELECT MAX(created_ms) FROM agentos_memory WHERE agent = ? AND thread = ?`), agent, thread).Scan(&last); err != nil {
		return false, fmt.Errorf("memory: last message: %w", err)
	}
	return last.Valid && time.Since(time.UnixMilli(last.Int64)) > cacheLasts, nil
}

// Result returns a stored tool result in full; false when the thread has none with this id.
func (s *Store) Result(ctx context.Context, agent, thread string, id int64) (string, bool, error) {
	var raw string
	err := s.db.SQL.QueryRowContext(ctx, s.db.Q(`SELECT message FROM agentos_memory WHERE agent = ? AND thread = ? AND seq = ?`), agent, thread, id).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("memory: result: %w", err)
	}
	var rec record
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return "", false, fmt.Errorf("memory: result: %w", err)
	}
	return rec.Text, rec.Role == models.RoleTool, nil
}

// Shorten shows only the start of old, long tool results; every other message stays complete. Results
// up to upTo stay short. When the history is still long, those before the last few turns are shortened
// too, but only when it pays: each change makes the provider read what is left again at full price, so it
// must save much more than that, or the thread has rested, or the history is over budget and whole turns
// would be lost. It returns the history to send, the new upTo, and how many results are short.
func Shorten(history []models.Message, ids []int64, upTo, budget int64, rested bool) ([]models.Message, int64, int) {
	var total, saves int64
	recent, turns := len(history), 0
	for i := len(history) - 1; i >= 0 && turns < completeTurns; i-- {
		if history[i].Role == models.RoleUser {
			recent, turns = i, turns+1
		}
	}
	for i, m := range history {
		size := tokens(m)
		if short, ok := shortened(m, ids[i]); ok {
			switch {
			case ids[i] <= upTo:
				size = tokens(short)
			case i < recent:
				saves += size - tokens(short)
			}
		}
		total += size
	}
	pays := rested || saves >= timesTheRest*(total-saves)
	if total > budget && saves > 0 || total > longHistory && saves >= worthwhile && pays {
		upTo = ids[recent-1]
	}
	out := make([]models.Message, len(history))
	count := 0
	for i, m := range history {
		out[i] = m
		if short, ok := shortened(m, ids[i]); ok && ids[i] <= upTo {
			out[i] = short
			count++
		}
	}
	return out, upTo, count
}

// shortened returns a long tool result with only its start and how to read the rest; false for other messages.
func shortened(m models.Message, id int64) (models.Message, bool) {
	text := m.Text()
	if m.Role != models.RoleTool || len(text) <= longResult {
		return m, false
	}
	start := tidy.Cut(text, shownOfResult)
	m.Parts = []models.Part{{Text: fmt.Sprintf("%s\n[This is an old result, so only its first %d of %d bytes are shown. "+
		"When you need the rest, call read_old_result with id %d.]", start, len(start), len(text), id)}}
	return m, true
}
