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
CREATE TABLE IF NOT EXISTS xref (
	source_system TEXT NOT NULL,
	source_id     TEXT NOT NULL,
	target_system TEXT NOT NULL,
	target_id     TEXT NOT NULL,
	PRIMARY KEY (source_system, source_id, target_system)
);
CREATE INDEX IF NOT EXISTS xref_target_idx ON xref (target_system, target_id);

-- Composed workflows (internal/composer). Configuration, not run state, so
-- DBResetter leaves it alone.
CREATE TABLE IF NOT EXISTS flows (
	id         TEXT PRIMARY KEY,
	definition TEXT NOT NULL,
	updated_at TEXT NOT NULL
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
	if err := migrate(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("migrate %s: %w", path, err)
	}
	return db, nil
}

// legacyWorkflowIDs maps the pre-scoping workflow IDs and cursor keys to
// their "<target>/<flow>" replacements, so an existing nexus.db keeps its
// cursors, ledger, run history and auto-poll switches.
var (
	legacyWorkflowIDs = map[string]string{
		"sync-contacts": "salesforce/sync_contacts",
		"sync-leads":    "salesforce/sync_leads",
		"sync-deals":    "salesforce/sync_deals",
		// ERP workflow's brief life under its pre-rename name.
		"sapling/sync_contacts": "sapling/sync_contacts",
	}
	legacyCursorKeys = map[string]string{
		"mockcrm:contacts":         "mockcrm:contacts:salesforce",
		"mockcrm:leads":            "mockcrm:leads:salesforce",
		"mockcrm:deals":            "mockcrm:deals:salesforce",
		"mockcrm:contacts:sapling": "mockcrm:contacts:sapling",
	}
)

// migrate renames legacy workflow IDs in place. It is idempotent: once
// renamed, there is nothing left to match.
func migrate(db *sql.DB) error {
	for old, next := range legacyWorkflowIDs {
		for _, table := range []string{"idempotency_ledger", "workflow_settings", "runs"} {
			// OR IGNORE: a row already present under the new ID wins.
			if _, err := db.Exec("UPDATE OR IGNORE "+table+" SET workflow_id = ? WHERE workflow_id = ?", next, old); err != nil {
				return fmt.Errorf("rename workflow %s in %s: %w", old, table, err)
			}
		}
	}
	for old, next := range legacyCursorKeys {
		if _, err := db.Exec("UPDATE OR IGNORE cursors SET key = ? WHERE key = ?", next, old); err != nil {
			return fmt.Errorf("rename cursor %s: %w", old, err)
		}
	}
	return nil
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

	for _, table := range []string{"cursors", "idempotency_ledger", "runs", "xref"} {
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
