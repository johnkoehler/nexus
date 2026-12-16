package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
)

// AutoPollStore holds the per-workflow "poll automatically" switch. A
// workflow with no stored choice falls back to the store's default.
type AutoPollStore interface {
	Enabled(ctx context.Context, workflowID string) (bool, error)
	Set(ctx context.Context, workflowID string, enabled bool) error
}

// SQLiteAutoPollStore persists the switch in nexus.db so it survives restarts.
type SQLiteAutoPollStore struct {
	db        *sql.DB
	defaultOn bool
}

func NewSQLiteAutoPollStore(db *sql.DB, defaultOn bool) *SQLiteAutoPollStore {
	return &SQLiteAutoPollStore{db: db, defaultOn: defaultOn}
}

func (s *SQLiteAutoPollStore) Enabled(ctx context.Context, workflowID string) (bool, error) {
	var v int
	err := s.db.QueryRowContext(ctx, `SELECT auto_poll FROM workflow_settings WHERE workflow_id = ?`, workflowID).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return s.defaultOn, nil
	}
	if err != nil {
		return false, fmt.Errorf("get auto-poll %s: %w", workflowID, err)
	}
	return v != 0, nil
}

func (s *SQLiteAutoPollStore) Set(ctx context.Context, workflowID string, enabled bool) error {
	v := 0
	if enabled {
		v = 1
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO workflow_settings (workflow_id, auto_poll) VALUES (?, ?)
		 ON CONFLICT(workflow_id) DO UPDATE SET auto_poll = excluded.auto_poll`, workflowID, v)
	if err != nil {
		return fmt.Errorf("set auto-poll %s: %w", workflowID, err)
	}
	return nil
}

// MemoryAutoPollStore is an in-memory AutoPollStore for tests.
type MemoryAutoPollStore struct {
	mu        sync.RWMutex
	defaultOn bool
	values    map[string]bool
}

func NewMemoryAutoPollStore(defaultOn bool) *MemoryAutoPollStore {
	return &MemoryAutoPollStore{defaultOn: defaultOn, values: make(map[string]bool)}
}

func (s *MemoryAutoPollStore) Enabled(_ context.Context, id string) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if v, ok := s.values[id]; ok {
		return v, nil
	}
	return s.defaultOn, nil
}

func (s *MemoryAutoPollStore) Set(_ context.Context, id string, enabled bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.values[id] = enabled
	return nil
}
