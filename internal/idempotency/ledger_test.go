package idempotency

import (
	"context"
	"path/filepath"
	"testing"

	"nexus/internal/platform"
)

func ledgers(t *testing.T) map[string]Ledger {
	t.Helper()
	db, err := platform.OpenDB(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	return map[string]Ledger{
		"memory": NewMemoryLedger(),
		"sqlite": NewSQLiteLedger(db, platform.RealClock{}),
	}
}

func TestLedger_SeenAndMarkSeen(t *testing.T) {
	ctx := context.Background()
	key := Key{WorkflowID: "wf", SourceSystem: "mockcrm", SourceID: "c1", PayloadHash: "abc"}

	for name, l := range ledgers(t) {
		t.Run(name, func(t *testing.T) {
			if seen, err := l.Seen(ctx, key); err != nil || seen {
				t.Fatalf("Seen before mark = %v, %v; want false, nil", seen, err)
			}
			// MarkSeen twice must be harmless (retries).
			for range 2 {
				if err := l.MarkSeen(ctx, key); err != nil {
					t.Fatalf("MarkSeen: %v", err)
				}
			}
			if seen, err := l.Seen(ctx, key); err != nil || !seen {
				t.Fatalf("Seen after mark = %v, %v; want true, nil", seen, err)
			}

			changed := key
			changed.PayloadHash = "def"
			if seen, _ := l.Seen(ctx, changed); seen {
				t.Errorf("a different payload hash must not count as seen")
			}
		})
	}
}

func TestHash(t *testing.T) {
	type p struct {
		A string
		B int
	}
	h1, _ := Hash(p{"x", 1})
	h2, _ := Hash(p{"x", 1})
	h3, _ := Hash(p{"x", 2})
	if h1 != h2 {
		t.Errorf("equal values hashed differently")
	}
	if h1 == h3 {
		t.Errorf("different values hashed equally")
	}
}
