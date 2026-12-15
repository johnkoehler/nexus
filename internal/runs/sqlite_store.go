package runs

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"

	"nexus/internal/platform"
)

// SQLiteStore is the Store used by the real binary. Run history is exactly
// what you want to inspect after the process has failed or restarted, so it
// lives in nexus.db rather than memory.
type SQLiteStore struct {
	db    *sql.DB
	clock platform.Clock
}

func NewSQLiteStore(db *sql.DB, clock platform.Clock) *SQLiteStore {
	return &SQLiteStore{db: db, clock: clock}
}

const cols = `id, workflow_id, source_system, external_id, status, source_payload,
	canonical_payload, target_payload, idempotency_key, cursor, error, created_at`

func (s *SQLiteStore) Append(ctx context.Context, rec Record) (Record, error) {
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = s.clock.Now()
	}
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO runs (workflow_id, source_system, external_id, status, source_payload,
			canonical_payload, target_payload, idempotency_key, cursor, error, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		rec.WorkflowID, rec.SourceSystem, rec.ExternalID, string(rec.Status), rec.SourcePayload,
		rec.CanonicalPayload, rec.TargetPayload, rec.IdempotencyKey,
		platform.FormatTime(rec.Cursor), rec.Error, platform.FormatTime(rec.CreatedAt))
	if err != nil {
		return Record{}, fmt.Errorf("insert run: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return Record{}, fmt.Errorf("insert run id: %w", err)
	}
	rec.ID = strconv.FormatInt(id, 10)
	return rec, nil
}

func (s *SQLiteStore) List(ctx context.Context) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+cols+` FROM runs ORDER BY created_at DESC, id DESC LIMIT 500`)
	if err != nil {
		return nil, fmt.Errorf("list runs: %w", err)
	}
	defer rows.Close()

	var out []Record
	for rows.Next() {
		rec, err := scan(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *SQLiteStore) Get(ctx context.Context, id string) (Record, bool, error) {
	rec, err := scan(s.db.QueryRowContext(ctx, `SELECT `+cols+` FROM runs WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Record{}, false, nil
	}
	if err != nil {
		return Record{}, false, err
	}
	return rec, true, nil
}

type scanner interface{ Scan(dest ...any) error }

func scan(sc scanner) (Record, error) {
	var (
		rec             Record
		id              int64
		status, cur, ts string
	)
	if err := sc.Scan(&id, &rec.WorkflowID, &rec.SourceSystem, &rec.ExternalID, &status,
		&rec.SourcePayload, &rec.CanonicalPayload, &rec.TargetPayload, &rec.IdempotencyKey,
		&cur, &rec.Error, &ts); err != nil {
		return Record{}, fmt.Errorf("scan run: %w", err)
	}
	rec.ID = strconv.FormatInt(id, 10)
	rec.Status = Status(status)

	var err error
	if rec.Cursor, err = platform.ParseTime(cur); err != nil {
		return Record{}, err
	}
	if rec.CreatedAt, err = platform.ParseTime(ts); err != nil {
		return Record{}, err
	}
	return rec, nil
}

// MemoryStore is an in-memory Store for tests.
type MemoryStore struct {
	recs []Record
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{} }

func (m *MemoryStore) Append(_ context.Context, rec Record) (Record, error) {
	rec.ID = strconv.Itoa(len(m.recs) + 1)
	if rec.CreatedAt.IsZero() {
		rec.CreatedAt = time.Now().UTC()
	}
	m.recs = append(m.recs, rec)
	return rec, nil
}

func (m *MemoryStore) List(context.Context) ([]Record, error) {
	out := make([]Record, len(m.recs))
	for i, r := range m.recs {
		out[len(m.recs)-1-i] = r
	}
	return out, nil
}

func (m *MemoryStore) Get(_ context.Context, id string) (Record, bool, error) {
	for _, r := range m.recs {
		if r.ID == id {
			return r, true, nil
		}
	}
	return Record{}, false, nil
}
