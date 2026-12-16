package platform

import (
	"context"
	"database/sql"
	"fmt"
	"time"

	_ "modernc.org/sqlite" // pure-Go SQLite driver, same stack as Mock CRM
)

// schema is applied on every start; every statement is idempotent.
const schema = `
CREATE TABLE IF NOT EXISTS cursors (
	key        TEXT PRIMARY KEY,
	value      TEXT NOT NULL,
	updated_at TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS idempotency_ledger (
	workflow_id   TEXT NOT NULL,
	source_system TEXT NOT NULL,
	source_id     TEXT NOT NULL,
	payload_hash  TEXT NOT NULL,
	created_at    TEXT NOT NULL,
	PRIMARY KEY (workflow_id, source_system, source_id, payload_hash)
);

CREATE TABLE IF NOT EXISTS workflow_settings (
	workflow_id TEXT PRIMARY KEY,
	auto_poll   INTEGER NOT NULL
);

CREATE TABLE IF NOT EXISTS runs (
	id                INTEGER PRIMARY KEY AUTOINCREMENT,
	workflow_id       TEXT NOT NULL,
	source_system     TEXT NOT NULL DEFAULT '',
	external_id       TEXT NOT NULL,
	status            TEXT NOT NULL,
	source_payload    TEXT NOT NULL DEFAULT '',
	canonical_payload TEXT NOT NULL DEFAULT '',
	target_payload    TEXT NOT NULL DEFAULT '',
	idempotency_key   TEXT NOT NULL DEFAULT '',
	cursor            TEXT NOT NULL DEFAULT '',
	error             TEXT NOT NULL DEFAULT '',
	created_at        TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS runs_created_idx ON runs (created_at DESC, id DESC);
`

// OpenDB opens (creating if needed) the single SQLite file that holds
// cursors, the idempotency ledger, and run history, and applies the schema.
func OpenDB(path string) (*sql.DB, error) {
	// busy_timeout + WAL let the poll loop, webhook receiver and web UI
	// share one file without "database is locked" errors.
	dsn := fmt.Sprintf("file:%s?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)", path)
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite %s: %w", path, err)
	}
	// One connection keeps SQLite writes serialized; plenty for this app.
	db.SetMaxOpenConns(1)

	if _, err := db.Exec(schema); err != nil {
		db.Close()
		return nil, fmt.Errorf("apply schema to %s: %w", path, err)
	}
	return db, nil
}

// TimeLayout is the fixed-width UTC layout used for every stored timestamp
// (and by Mock CRM), so values sort lexically and round-trip exactly.
const TimeLayout = "2006-01-02T15:04:05.000Z"

// FormatTime renders t in TimeLayout, or "" for the zero time.
func FormatTime(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format(TimeLayout)
}

// ParseTime is the inverse of FormatTime; "" yields the zero time.
func ParseTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(TimeLayout, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse time %q: %w", s, err)
	}
	return t, nil
}

// DBResetter wipes all Nexus state (cursors, idempotency ledger, run
// history) while keeping the schema, so the next poll starts from scratch.
type DBResetter struct{ db *sql.DB }

func NewDBResetter(db *sql.DB) *DBResetter { return &DBResetter{db: db} }

func (r *DBResetter) Reset(ctx context.Context) error {
	tx, err := r.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin reset: %w", err)
	}
	defer tx.Rollback()

	for _, table := range []string{"cursors", "idempotency_ledger", "runs"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
			return fmt.Errorf("clear %s: %w", table, err)
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM sqlite_sequence WHERE name = 'runs'"); err != nil {
		return fmt.Errorf("reset runs id sequence: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit reset: %w", err)
	}
	return nil
}
