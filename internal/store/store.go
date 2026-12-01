// Package store is the only package that talks to SQLite. It creates the
// schema on startup and exposes one small function per query.
package store

import (
	"database/sql"
	"errors"
	"fmt"
	"time"

	// A blank import runs the driver's init function, which registers
	// "sqlite" with database/sql. We do not call anything in this package
	// directly, so the name is thrown away.
	_ "modernc.org/sqlite"
)

// ErrNotFound is returned when the requested row does not exist.
var ErrNotFound = errors.New("not found")

// ErrConflict is returned when a unique value (such as an agent name) is
// already taken.
var ErrConflict = errors.New("already exists")

// Store wraps the database handle.
type Store struct {
	db *sql.DB
}

// schema is the whole database, exactly as in PROJECT.md section 7. The
// IF NOT EXISTS clauses make it safe to run on every startup.
const schema = `
CREATE TABLE IF NOT EXISTS checks (
  id               INTEGER PRIMARY KEY,
  name             TEXT    NOT NULL,
  url              TEXT    NOT NULL,
  interval_seconds INTEGER NOT NULL DEFAULT 60,
  timeout_seconds  INTEGER NOT NULL DEFAULT 10,
  expected_status  INTEGER NOT NULL DEFAULT 200,
  enabled          INTEGER NOT NULL DEFAULT 1,
  created_at       TEXT    NOT NULL
);

CREATE TABLE IF NOT EXISTS agents (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL UNIQUE,
  key_hash   TEXT NOT NULL UNIQUE,
  last_seen  TEXT,
  created_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS assignments (
  check_id INTEGER NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
  agent_id INTEGER NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  PRIMARY KEY (check_id, agent_id)
);

CREATE TABLE IF NOT EXISTS results (
  id          INTEGER PRIMARY KEY,
  check_id    INTEGER NOT NULL REFERENCES checks(id) ON DELETE CASCADE,
  agent_id    INTEGER NOT NULL REFERENCES agents(id) ON DELETE CASCADE,
  checked_at  TEXT    NOT NULL,
  ok          INTEGER NOT NULL,
  status_code INTEGER,
  latency_ms  INTEGER,
  error       TEXT
);
CREATE INDEX IF NOT EXISTS idx_results_lookup ON results(check_id, agent_id, checked_at DESC);

CREATE TABLE IF NOT EXISTS check_state (
  check_id INTEGER PRIMARY KEY REFERENCES checks(id) ON DELETE CASCADE,
  status   TEXT NOT NULL DEFAULT 'unknown',
  since    TEXT NOT NULL
);
`

// Open opens (or creates) the SQLite file at path and creates the schema.
func Open(path string) (*Store, error) {
	// _pragma settings are applied to every new connection. foreign_keys has
	// to be set per connection, so it belongs in the DSN rather than in a
	// one-off PRAGMA statement.
	dsn := "file:" + path + "?_pragma=foreign_keys(1)&_pragma=journal_mode(WAL)&_pragma=busy_timeout(5000)"

	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, err
	}

	// SQLite allows only one writer at a time. One connection avoids
	// "database is locked" errors, and this app is far too small to need more.
	db.SetMaxOpenConns(1)

	if err := db.Ping(); err != nil {
		db.Close()
		return nil, fmt.Errorf("open database: %w", err)
	}

	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}

	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

// nowUTC is the timestamp format used everywhere: UTC RFC 3339 text.
func nowUTC() string {
	return time.Now().UTC().Format(time.RFC3339)
}

// mustAffectOne turns "the statement changed zero rows" into ErrNotFound, so
// update and delete handlers can answer 404 without repeating the check.
func mustAffectOne(res sql.Result) error {
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}

	return nil
}
