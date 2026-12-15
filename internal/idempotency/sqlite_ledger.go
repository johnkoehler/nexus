package idempotency

import (
	"context"
	"database/sql"
	"fmt"

	"nexus/internal/platform"
)

// SQLiteLedger is the Ledger used by the real binary; it shares nexus.db
// (see platform.OpenDB) so dedup survives restarts.
type SQLiteLedger struct {
	db    *sql.DB
	clock platform.Clock
}

func NewSQLiteLedger(db *sql.DB, clock platform.Clock) *SQLiteLedger {
	return &SQLiteLedger{db: db, clock: clock}
}

func (l *SQLiteLedger) Seen(ctx context.Context, k Key) (bool, error) {
	var one int
	err := l.db.QueryRowContext(ctx,
		`SELECT 1 FROM idempotency_ledger
		 WHERE workflow_id = ? AND source_system = ? AND source_id = ? AND payload_hash = ?`,
		k.WorkflowID, k.SourceSystem, k.SourceID, k.PayloadHash).Scan(&one)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("ledger lookup: %w", err)
	}
	return true, nil
}

func (l *SQLiteLedger) MarkSeen(ctx context.Context, k Key) error {
	_, err := l.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO idempotency_ledger
		 (workflow_id, source_system, source_id, payload_hash, created_at) VALUES (?, ?, ?, ?, ?)`,
		k.WorkflowID, k.SourceSystem, k.SourceID, k.PayloadHash, platform.FormatTime(l.clock.Now()))
	if err != nil {
		return fmt.Errorf("ledger insert: %w", err)
	}
	return nil
}
