package platform

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"sync"
	"time"
)

// CursorStore persists the "last synced since" watermark per poll source so
// restarts resume incrementally instead of re-fetching everything.
type CursorStore interface {
	// Get returns the stored cursor for key, or the zero time if unset.
	Get(ctx context.Context, key string) (time.Time, error)
	Set(ctx context.Context, key string, value time.Time) error
}

// SQLiteCursorStore is the CursorStore used by the real binary.
type SQLiteCursorStore struct {
	db    *sql.DB
	clock Clock
}

func NewSQLiteCursorStore(db *sql.DB, clock Clock) *SQLiteCursorStore {
	return &SQLiteCursorStore{db: db, clock: clock}
}

func (s *SQLiteCursorStore) Get(ctx context.Context, key string) (time.Time, error) {
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM cursors WHERE key = ?`, key).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, nil
	}
	if err != nil {
		return time.Time{}, fmt.Errorf("get cursor %s: %w", key, err)
	}
	t, err := ParseTime(raw)
	if err != nil {
		return time.Time{}, fmt.Errorf("get cursor %s: %w", key, err)
	}
	return t, nil
}

func (s *SQLiteCursorStore) Set(ctx context.Context, key string, value time.Time) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO cursors (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, FormatTime(value), FormatTime(s.clock.Now()))
	if err != nil {
		return fmt.Errorf("set cursor %s: %w", key, err)
	}
	return nil
}

// MemoryCursorStore is an in-memory CursorStore for tests.
type MemoryCursorStore struct {
	mu      sync.RWMutex
	cursors map[string]time.Time
}

func NewMemoryCursorStore() *MemoryCursorStore {
	return &MemoryCursorStore{cursors: make(map[string]time.Time)}
}

func (s *MemoryCursorStore) Get(_ context.Context, key string) (time.Time, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.cursors[key], nil
}

func (s *MemoryCursorStore) Set(_ context.Context, key string, value time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cursors[key] = value
	return nil
}
