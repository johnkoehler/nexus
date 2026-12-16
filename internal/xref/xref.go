// Package xref is the cross-reference map between a record's ID in one
// system and the ID of its counterpart in another ("salesforce 003A1 is
// mockcrm c9"). Targets that can't store the source's ID (Mock CRM assigns
// its own) need it to turn "upsert" into update-or-create, and it lets a
// workflow recognise records that originated in the system it would write to.
package xref

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
)

// Ref identifies a record in one system.
type Ref struct {
	System string
	ID     string
}

// Store maps source records to their counterparts in target systems.
type Store interface {
	// Target returns the target system's ID for a source record, if linked.
	Target(ctx context.Context, source Ref, targetSystem string) (string, bool, error)
	// Origin returns the source record a target record was created from, if
	// the target record was created by Nexus from a record in sourceSystem.
	Origin(ctx context.Context, target Ref, sourceSystem string) (string, bool, error)
	// Link records source -> target, replacing any earlier link for the same source and target system.
	Link(ctx context.Context, source, target Ref) error
}

// SQLiteStore shares nexus.db (see platform.OpenDB).
type SQLiteStore struct{ db *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{db: db} }

func (s *SQLiteStore) Target(ctx context.Context, source Ref, targetSystem string) (string, bool, error) {
	var id string
	err := s.db.QueryRowContext(ctx,
		`SELECT target_id FROM xref WHERE source_system = ? AND source_id = ? AND target_system = ?`,
		source.System, source.ID, targetSystem).Scan(&id)
	return result(id, err, "target")
}

func (s *SQLiteStore) Origin(ctx context.Context, target Ref, sourceSystem string) (string, bool, error) {
	var id string
	err := s.db.QueryRowContext(ctx,
		`SELECT source_id FROM xref WHERE target_system = ? AND target_id = ? AND source_system = ?`,
		target.System, target.ID, sourceSystem).Scan(&id)
	return result(id, err, "origin")
}

func (s *SQLiteStore) Link(ctx context.Context, source, target Ref) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO xref (source_system, source_id, target_system, target_id) VALUES (?, ?, ?, ?)
		 ON CONFLICT(source_system, source_id, target_system) DO UPDATE SET target_id = excluded.target_id`,
		source.System, source.ID, target.System, target.ID)
	if err != nil {
		return fmt.Errorf("xref link: %w", err)
	}
	return nil
}

func result(id string, err error, what string) (string, bool, error) {
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("xref %s lookup: %w", what, err)
	}
	return id, true, nil
}

// MemoryStore is an in-memory Store for tests.
type MemoryStore struct {
	mu    sync.Mutex
	links map[[3]string]string // (source system, source id, target system) -> target id
}

func NewMemoryStore() *MemoryStore { return &MemoryStore{links: map[[3]string]string{}} }

func (m *MemoryStore) Target(_ context.Context, s Ref, ts string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	id, ok := m.links[[3]string{s.System, s.ID, ts}]
	return id, ok, nil
}

func (m *MemoryStore) Origin(_ context.Context, t Ref, ss string) (string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for k, v := range m.links {
		if k[0] == ss && k[2] == t.System && v == t.ID {
			return k[1], true, nil
		}
	}
	return "", false, nil
}

func (m *MemoryStore) Link(_ context.Context, s, t Ref) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.links[[3]string{s.System, s.ID, t.System}] = t.ID
	return nil
}
