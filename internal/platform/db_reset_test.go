package platform

import (
	"context"
	"path/filepath"
	"testing"
)

func TestDBResetter_ClearsAllState(t *testing.T) {
	db, err := OpenDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	stmts := []string{
		`INSERT INTO cursors VALUES ('k','v','t')`,
		`INSERT INTO idempotency_ledger VALUES ('w','s','1','h','t')`,
		`INSERT INTO runs (workflow_id, external_id, status, created_at) VALUES ('w','1','SYNCED','t')`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}

	if err := NewDBResetter(db).Reset(context.Background()); err != nil {
		t.Fatalf("Reset: %v", err)
	}

	for _, table := range []string{"cursors", "idempotency_ledger", "runs"} {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: count=%d err=%v, want 0", table, n, err)
		}
	}
}
