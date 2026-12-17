package composer

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"nexus/internal/platform"
)

// Store persists flows. It stores drafts as-is: validation gates running a
// flow (workflows.Compose), not saving one, so a half-built canvas survives.
type Store interface {
	// Save inserts or replaces the flow with f.ID.
	Save(ctx context.Context, f Flow) error
	Get(ctx context.Context, id string) (Flow, bool, error)
	// List returns every flow ordered by id.
	List(ctx context.Context) ([]Flow, error)
	Delete(ctx context.Context, id string) error
}

// SQLiteStore keeps flows in nexus.db (the flows table is created by
// platform.OpenDB). Each flow is one JSON document.
type SQLiteStore struct {
	db    *sql.DB
	clock platform.Clock
}

func NewSQLiteStore(db *sql.DB, clock platform.Clock) *SQLiteStore {
	return &SQLiteStore{db: db, clock: clock}
}

func (s *SQLiteStore) Save(ctx context.Context, f Flow) error {
	if f.ID == "" {
		return errors.New("save flow: empty id")
	}
	doc, err := f.MarshalIndent()
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO flows (id, definition, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(id) DO UPDATE SET definition = excluded.definition, updated_at = excluded.updated_at`,
		f.ID, string(doc), platform.FormatTime(s.clock.Now()))
	if err != nil {
		return fmt.Errorf("save flow %s: %w", f.ID, err)
	}
	return nil
}

func (s *SQLiteStore) Get(ctx context.Context, id string) (Flow, bool, error) {
	var doc string
	err := s.db.QueryRowContext(ctx, `SELECT definition FROM flows WHERE id = ?`, id).Scan(&doc)
	if errors.Is(err, sql.ErrNoRows) {
		return Flow{}, false, nil
	}
	if err != nil {
		return Flow{}, false, fmt.Errorf("get flow %s: %w", id, err)
	}
	f, err := ParseFlow([]byte(doc))
	if err != nil {
		return Flow{}, false, fmt.Errorf("get flow %s: %w", id, err)
	}
	return f, true, nil
}

func (s *SQLiteStore) List(ctx context.Context) ([]Flow, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, definition FROM flows ORDER BY id`)
	if err != nil {
		return nil, fmt.Errorf("list flows: %w", err)
	}
	defer rows.Close()
	var out []Flow
	for rows.Next() {
		var id, doc string
		if err := rows.Scan(&id, &doc); err != nil {
			return nil, fmt.Errorf("list flows: %w", err)
		}
		f, err := ParseFlow([]byte(doc))
		if err != nil {
			return nil, fmt.Errorf("list flows: flow %s: %w", id, err)
		}
		out = append(out, f)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list flows: %w", err)
	}
	return out, nil
}

func (s *SQLiteStore) Delete(ctx context.Context, id string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM flows WHERE id = ?`, id); err != nil {
		return fmt.Errorf("delete flow %s: %w", id, err)
	}
	return nil
}
