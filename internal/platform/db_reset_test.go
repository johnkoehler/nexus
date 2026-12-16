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
		`INSERT INTO xref VALUES ('salesforce','a','mockcrm','b')`,
	}
	for _, s := range stmts {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}

	if err := NewDBResetter(db).Reset(context.Background()); err != nil {
		t.Fatalf("Reset: %v", err)
	}

	for _, table := range []string{"cursors", "idempotency_ledger", "runs", "xref"} {
		var n int
		if err := db.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil || n != 0 {
			t.Errorf("%s: count=%d err=%v, want 0", table, n, err)
		}
	}
}

func TestOpenDB_MigratesLegacyWorkflowIDs(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.db")
	db, err := OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{
		`INSERT INTO cursors VALUES ('mockcrm:contacts','2026-12-14T08:00:00.000Z','t')`,
		`INSERT INTO idempotency_ledger VALUES ('sync-contacts','mockcrm','c1','h','t')`,
		`INSERT INTO workflow_settings VALUES ('sync-deals',1)`,
		`INSERT INTO runs (workflow_id, external_id, status, created_at) VALUES ('sync-leads','l1','SYNCED','t')`,
	} {
		if _, err := db.Exec(s); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()

	for i := 0; i < 2; i++ { // second open proves idempotence
		if db, err = OpenDB(path); err != nil {
			t.Fatal(err)
		}
		for q, want := range map[string]string{
			`SELECT key FROM cursors`:                    "mockcrm:contacts:salesforce",
			`SELECT workflow_id FROM idempotency_ledger`: "salesforce/sync_contacts",
			`SELECT workflow_id FROM workflow_settings`:  "salesforce/sync_deals",
			`SELECT workflow_id FROM runs`:               "salesforce/sync_leads",
		} {
			var got string
			if err := db.QueryRow(q).Scan(&got); err != nil || got != want {
				t.Errorf("%s = %q (%v), want %q", q, got, err, want)
			}
		}
		db.Close()
	}
}
