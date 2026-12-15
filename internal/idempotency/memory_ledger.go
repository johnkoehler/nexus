package idempotency

import (
	"context"
	"sync"
)

// MemoryLedger is an in-memory Ledger for tests.
type MemoryLedger struct {
	mu   sync.Mutex
	seen map[Key]struct{}
}

func NewMemoryLedger() *MemoryLedger {
	return &MemoryLedger{seen: make(map[Key]struct{})}
}

func (l *MemoryLedger) Seen(_ context.Context, key Key) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.seen[key]
	return ok, nil
}

func (l *MemoryLedger) MarkSeen(_ context.Context, key Key) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.seen[key] = struct{}{}
	return nil
}
