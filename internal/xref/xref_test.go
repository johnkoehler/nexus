package xref

import (
	"context"
	"path/filepath"
	"testing"

	"nexus/internal/platform"
)

func TestStores(t *testing.T) {
	db, err := platform.OpenDB(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for name, s := range map[string]Store{"sqlite": NewSQLiteStore(db), "memory": NewMemoryStore()} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			sf, crm := Ref{"salesforce", "003A"}, Ref{"mockcrm", "c9"}
			if _, ok, _ := s.Target(ctx, sf, "mockcrm"); ok {
				t.Fatal("unexpected link")
			}
			if err := s.Link(ctx, sf, crm); err != nil {
				t.Fatal(err)
			}
			if id, ok, err := s.Target(ctx, sf, "mockcrm"); err != nil || !ok || id != "c9" {
				t.Fatalf("target = %q %v %v", id, ok, err)
			}
			if id, ok, err := s.Origin(ctx, crm, "salesforce"); err != nil || !ok || id != "003A" {
				t.Fatalf("origin = %q %v %v", id, ok, err)
			}
			if _, ok, _ := s.Origin(ctx, crm, "sapling"); ok {
				t.Fatal("origin must be per source system")
			}
			if err := s.Link(ctx, sf, Ref{"mockcrm", "c10"}); err != nil { // relink replaces
				t.Fatal(err)
			}
			if id, _, _ := s.Target(ctx, sf, "mockcrm"); id != "c10" {
				t.Fatalf("relink = %q", id)
			}
		})
	}
}
