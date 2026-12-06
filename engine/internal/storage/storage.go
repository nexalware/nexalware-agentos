// Package storage opens the owner's database, a private SQLite file or Postgres, for engine modules.
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	_ "modernc.org/sqlite"

	"github.com/nexalware/nexalware-agentos/engine/internal/kernel"
)

// Kinds of database.
const (
	SQLite   = "sqlite"
	Postgres = "postgres"
	None     = "none"
)

// retryAfter is how long a database that could not be opened is left before the next try.
const retryAfter = 30 * time.Second

// ErrOff is returned by Use when the owner turned the database off.
var ErrOff = errors.New("turned off on this engine")

// Config says which database to open; two equal configs need no reconnect.
//
// Fields:
//
//	URL: The Postgres address, read from .env.
type Config struct {
	Kind string
	Path string
	URL  string
}

// DB is an open database.
type DB struct {
	SQL      *sql.DB
	Postgres bool
}

// Open opens a database; a SQLite file and its folder are created readable only by the engine's user.
func Open(ctx context.Context, cfg Config) (*DB, error) {
	if cfg.Kind == Postgres {
		db, err := sql.Open("pgx", cfg.URL)
		if err != nil {
			return nil, errors.New("the Postgres address is not valid")
		}
		db.SetMaxOpenConns(16)
		return check(ctx, &DB{SQL: db, Postgres: true})
	}
	if err := os.MkdirAll(filepath.Dir(cfg.Path), 0o700); err != nil {
		return nil, fmt.Errorf("create the folder for %s: %w", cfg.Path, err)
	}
	f, err := os.OpenFile(cfg.Path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", cfg.Path, err)
	}
	f.Close()
	dsn := "file:" + cfg.Path + "?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)&_pragma=synchronous(FULL)&_txlock=immediate"
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open %s: %w", cfg.Path, err)
	}
	return check(ctx, &DB{SQL: db})
}

// check makes sure the database answers.
func check(ctx context.Context, db *DB) (*DB, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	if err := db.SQL.PingContext(ctx); err != nil {
		db.SQL.Close()
		return nil, fmt.Errorf("connect: %w", err)
	}
	return db, nil
}

// Q rewrites ? placeholders as $1, $2, ... for Postgres.
func (d *DB) Q(q string) string {
	if !d.Postgres {
		return q
	}
	var b strings.Builder
	n := 0
	for _, r := range q {
		if r == '?' {
			n++
			b.WriteString("$" + strconv.Itoa(n))
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

// Close releases the database.
func (d *DB) Close() error {
	return d.SQL.Close()
}

// handle is an open database with the users holding it, so a replaced one closes only once they finish.
type handle struct {
	db      *DB
	users   int
	retired bool
}

// Holder opens a module's database on first use, reopens it when settings change, and keeps the old
// one open for whoever still uses it.
//
// Fields:
//
//	prepare: Creates the module's tables after each open.
type Holder struct {
	name    string
	prepare func(context.Context, *DB) error
	log     func() *slog.Logger

	mu      sync.Mutex
	cfg     Config
	current *handle
	lastErr error
	lastTry time.Time
}

// NewHolder creates a holder; nothing opens until Use.
func NewHolder(name string, prepare func(context.Context, *DB) error, log func() *slog.Logger) *Holder {
	return &Holder{name: name, prepare: prepare, log: log}
}

// Configure applies settings; an unchanged config keeps the open database.
func (h *Holder) Configure(cfg Config) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if cfg == h.cfg {
		return
	}
	h.retire()
	h.cfg, h.lastErr, h.lastTry = cfg, nil, time.Time{}
}

// retire stops handing out the current database and closes it once unused; h.mu is held.
func (h *Holder) retire() {
	if h.current == nil {
		return
	}
	h.current.retired = true
	if h.current.users == 0 {
		h.current.db.Close()
	}
	h.current = nil
}

// Use returns the database and a release to call when done with it.
func (h *Holder) Use(ctx context.Context) (*DB, func(), error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cfg.Kind == None || h.cfg.Kind == "" {
		return nil, nil, ErrOff
	}
	if h.current == nil {
		if h.lastErr != nil && time.Since(h.lastTry) < retryAfter {
			return nil, nil, h.lastErr
		}
		h.lastTry = time.Now()
		db, err := Open(ctx, h.cfg)
		if err == nil {
			if err = h.prepare(ctx, db); err != nil {
				db.Close()
			}
		}
		if err != nil {
			h.lastErr = fmt.Errorf("%s store: %w", h.name, err)
			h.log().Warn("store unavailable", "store", h.cfg.Kind, "error", err)
			return nil, nil, h.lastErr
		}
		h.lastErr = nil
		h.current = &handle{db: db}
	}
	cur := h.current
	cur.users++
	var once sync.Once
	return cur.db, func() { once.Do(func() { h.release(cur) }) }, nil
}

// release ends one use of a database.
func (h *Holder) release(cur *handle) {
	h.mu.Lock()
	defer h.mu.Unlock()
	cur.users--
	if cur.retired && cur.users == 0 {
		cur.db.Close()
	}
}

// Health is degraded while the database cannot be reached.
func (h *Holder) Health() kernel.Health {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.lastErr != nil {
		return kernel.Health{State: kernel.Degraded, Reason: h.lastErr.Error()}
	}
	return kernel.Health{State: kernel.Ready}
}

// Close closes the database once nobody uses it.
func (h *Holder) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.retire()
}

// Resolve reads a [section]'s store, path and database_address_in_env settings into a Config.
func Resolve(section, kind, path, urlEnv, defaultPath, defaultURLEnv string, getenv func(string) string, allowNone bool) (Config, error) {
	cfg := Config{Kind: kind, Path: path}
	if cfg.Kind == "" {
		cfg.Kind = SQLite
	}
	switch cfg.Kind {
	case SQLite:
		if cfg.Path == "" {
			cfg.Path = defaultPath
		}
	case Postgres:
		if cfg.Path != "" {
			return Config{}, fmt.Errorf("%s.path is for sqlite only; postgres reads its address from the .env variable named by database_address_in_env", section)
		}
		name := urlEnv
		if name == "" {
			name = defaultURLEnv
		}
		if getenv != nil {
			cfg.URL = getenv(name)
		}
		if cfg.URL == "" {
			return Config{}, fmt.Errorf("%s.store is postgres, but %s is not set in .env", section, name)
		}
	case None:
		if !allowNone {
			return Config{}, fmt.Errorf("%s.store cannot be none; use sqlite or postgres", section)
		}
	default:
		if allowNone {
			return Config{}, fmt.Errorf("%s.store must be sqlite, postgres or none, not %q", section, cfg.Kind)
		}
		return Config{}, fmt.Errorf("%s.store must be sqlite or postgres, not %q", section, cfg.Kind)
	}
	return cfg, nil
}
