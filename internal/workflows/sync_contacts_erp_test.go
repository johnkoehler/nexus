package workflows

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/sapling"
	"nexus/internal/idempotency"
	"nexus/internal/platform"
	"nexus/internal/runs"
)

type fakeERP struct {
	pushed []sapling.RawCustomer
	err    error
}

func (f *fakeERP) UpsertCustomer(_ context.Context, c sapling.RawCustomer) error {
	if f.err != nil {
		return f.err
	}
	f.pushed = append(f.pushed, c)
	return nil
}

func testDeps() (Deps, platform.CursorStore, *runs.MemoryStore) {
	cursors, store := platform.NewMemoryCursorStore(), runs.NewMemoryStore()
	return Deps{
		Cursors: cursors,
		Ledger:  idempotency.NewMemoryLedger(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Runs:    store,
		Retry:   platform.RetryPolicy{MaxAttempts: 3, BaseDelay: time.Millisecond},
	}, cursors, store
}

func TestERPContacts_PushesCustomerAndUsesOwnCursor(t *testing.T) {
	deps, cursors, _ := testDeps()
	erp := &fakeERP{}
	wf := &ERPContactsWorkflow{Deps: deps, Sink: erp,
		Source: &fakeSource{contacts: []mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)}}}
	ctx := context.Background()

	if wf.ID() != "sapling/sync_contacts" {
		t.Fatalf("id = %q", wf.ID())
	}
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	want := sapling.RawCustomer{Name: "Acme", Email: "ada@example.com", ExternalRef: "mockcrm:c1"}
	if len(erp.pushed) != 1 || erp.pushed[0] != want {
		t.Fatalf("pushed = %+v, want %+v", erp.pushed, want)
	}
	if c, _ := cursors.Get(ctx, ERPContactsCursorKey); !c.Equal(mustTime(t, ts1)) {
		t.Errorf("cursor = %v", c)
	}
	if c, _ := cursors.Get(ctx, SalesforceContactsCursorKey); !c.IsZero() {
		t.Errorf("salesforce cursor must be untouched, got %v", c)
	}
	// Second run: nothing new, nothing pushed.
	if err := wf.Run(ctx); err != nil || len(erp.pushed) != 1 {
		t.Fatalf("rerun: %v pushed=%d", err, len(erp.pushed))
	}
}

func TestERPContacts_TargetErrorFreezesCursor(t *testing.T) {
	deps, cursors, store := testDeps()
	erp := &fakeERP{err: errors.New("erp down")}
	wf := &ERPContactsWorkflow{Deps: deps, Sink: erp,
		Source: &fakeSource{contacts: []mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)}}}
	ctx := context.Background()

	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if got := statuses(t, store); len(got) != 1 || got[0] != runs.StatusTargetError {
		t.Fatalf("statuses = %v", got)
	}
	if c, _ := cursors.Get(ctx, ERPContactsCursorKey); !c.IsZero() {
		t.Fatalf("cursor must not advance, got %v", c)
	}
	erp.err = nil // recovered: the retry succeeds
	if err := wf.Run(ctx); err != nil || len(erp.pushed) != 1 {
		t.Fatalf("retry: %v pushed=%d", err, len(erp.pushed))
	}
}

func newFanout(src *fakeSource, sf *fakeSink, erp *fakeERP) (*FanoutContactsWorkflow, platform.CursorStore, *runs.MemoryStore) {
	deps, cursors, store := testDeps()
	return &FanoutContactsWorkflow{Deps: deps, Source: src, Salesforce: sf, ERP: erp}, cursors, store
}

func TestFanout_WritesBothTargetsFromOnePoll(t *testing.T) {
	src := &fakeSource{contacts: []mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)}}
	sf, erp := &fakeSink{}, &fakeERP{}
	wf, cursors, store := newFanout(src, sf, erp)
	ctx := context.Background()

	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if src.calls != 1 {
		t.Errorf("source polled %d times, want 1", src.calls)
	}
	if len(sf.pushed) != 1 || len(erp.pushed) != 1 || erp.pushed[0].ExternalRef != "mockcrm:c1" {
		t.Fatalf("sf=%+v erp=%+v", sf.pushed, erp.pushed)
	}
	if got := statuses(t, store); len(got) != 1 || got[0] != runs.StatusSynced {
		t.Fatalf("statuses = %v, want one SYNCED", got)
	}
	list, _ := store.List(ctx)
	if !strings.Contains(list[0].TargetPayload, "salesforce") || !strings.Contains(list[0].TargetPayload, "sapling") {
		t.Errorf("target payload should show both targets: %s", list[0].TargetPayload)
	}
	if c, _ := cursors.Get(ctx, FanoutContactsCursorKey); !c.Equal(mustTime(t, ts1)) {
		t.Errorf("cursor = %v", c)
	}
}

func TestFanout_OneTargetFailingFreezesCursorAndRetriesBoth(t *testing.T) {
	src := &fakeSource{contacts: []mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)}}
	sf, erp := &fakeSink{}, &fakeERP{err: errors.New("erp down")}
	wf, cursors, store := newFanout(src, sf, erp)
	ctx := context.Background()

	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	// Salesforce was still attempted even though the ERP failed.
	if len(sf.pushed) != 1 {
		t.Fatalf("salesforce pushes = %d, want 1", len(sf.pushed))
	}
	list, _ := store.List(ctx)
	if list[0].Status != runs.StatusTargetError || !strings.Contains(list[0].Error, "sapling") || strings.Contains(list[0].Error, "salesforce") {
		t.Fatalf("run = %s %q", list[0].Status, list[0].Error)
	}
	if c, _ := cursors.Get(ctx, FanoutContactsCursorKey); !c.IsZero() {
		t.Fatalf("cursor must not advance, got %v", c)
	}

	erp.err = nil
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(erp.pushed) != 1 || len(sf.pushed) != 2 { // idempotent re-send to salesforce
		t.Fatalf("erp=%d sf=%d", len(erp.pushed), len(sf.pushed))
	}
	if c, _ := cursors.Get(ctx, FanoutContactsCursorKey); !c.Equal(mustTime(t, ts1)) {
		t.Errorf("cursor after recovery = %v", c)
	}
	// Fully synced now: a further run is a no-op.
	if err := wf.Run(ctx); err != nil || len(erp.pushed) != 1 || len(sf.pushed) != 2 {
		t.Fatalf("rerun: %v", err)
	}
}
