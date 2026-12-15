package runs

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"nexus/internal/platform"
)

func TestSQLiteStore_RoundTripAndPersistence(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")

	db, err := platform.OpenDB(path)
	if err != nil {
		t.Fatalf("OpenDB: %v", err)
	}
	store := NewSQLiteStore(db, platform.RealClock{})

	cursor := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)
	saved, err := store.Append(ctx, Record{
		WorkflowID: "wf", SourceSystem: "mockcrm", ExternalID: "c1", Status: StatusSynced,
		SourcePayload: "{}", IdempotencyKey: "k", Cursor: cursor,
	})
	if err != nil {
		t.Fatalf("Append: %v", err)
	}
	db.Close()

	// Reopen: history must survive a restart.
	db, err = platform.OpenDB(path)
	if err != nil {
		t.Fatalf("reopen: %v", err)
	}
	defer db.Close()
	store = NewSQLiteStore(db, platform.RealClock{})

	got, ok, err := store.Get(ctx, saved.ID)
	if err != nil || !ok {
		t.Fatalf("Get = %v, %v", ok, err)
	}
	if got.ExternalID != "c1" || got.Status != StatusSynced || !got.Cursor.Equal(cursor) {
		t.Errorf("unexpected record: %+v", got)
	}

	if _, ok, _ := store.Get(ctx, "999"); ok {
		t.Errorf("Get(999) found a record")
	}

	list, err := store.List(ctx)
	if err != nil || len(list) != 1 {
		t.Errorf("List = %d records, %v; want 1", len(list), err)
	}
}
