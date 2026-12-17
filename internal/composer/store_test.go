package composer

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"nexus/internal/platform"
)

func TestSQLiteStore_SaveGetListDeleteAndPersistence(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "nexus.db")
	db, err := platform.OpenDB(path)
	if err != nil {
		t.Fatal(err)
	}
	store := NewSQLiteStore(db, platform.RealClock{})

	if _, ok, err := store.Get(ctx, "nope"); err != nil || ok {
		t.Fatalf("Get missing = ok %v, err %v", ok, err)
	}
	if err := store.Save(ctx, Flow{}); err == nil {
		t.Fatal("expected an error saving a flow without an id")
	}

	b, a := validFlow(), validFlow()
	b.ID, a.ID = "b/flow", "a/flow"
	for _, f := range []Flow{b, a} {
		if err := store.Save(ctx, f); err != nil {
			t.Fatal(err)
		}
	}
	// Drafts that would fail validation are still saved.
	draft := Flow{ID: "c/draft", Nodes: []Node{{ID: "x", Block: "no.such.block"}}}
	if err := store.Save(ctx, draft); err != nil {
		t.Fatalf("saving a draft: %v", err)
	}
	// Saving the same id replaces it.
	a.Name = "renamed"
	if err := store.Save(ctx, a); err != nil {
		t.Fatal(err)
	}

	// Persists across a reopen.
	db.Close()
	if db, err = platform.OpenDB(path); err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store = NewSQLiteStore(db, platform.RealClock{})

	got, err := store.List(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if want := []Flow{a, b, draft}; !reflect.DeepEqual(got, want) {
		t.Errorf("List = %+v\nwant %+v", got, want)
	}
	if err := store.Delete(ctx, "b/flow"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := store.Get(ctx, "b/flow"); ok {
		t.Error("flow still present after Delete")
	}
}

func TestResetKeepsFlows(t *testing.T) {
	ctx := context.Background()
	db, err := platform.OpenDB(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewSQLiteStore(db, platform.RealClock{})
	if err := store.Save(ctx, validFlow()); err != nil {
		t.Fatal(err)
	}
	if err := platform.NewDBResetter(db).Reset(ctx); err != nil {
		t.Fatal(err)
	}
	if list, _ := store.List(ctx); len(list) != 1 {
		t.Errorf("flows after reset = %d, want 1 (flows are configuration)", len(list))
	}
}
