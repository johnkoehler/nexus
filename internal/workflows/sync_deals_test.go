package workflows

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	"nexus/internal/idempotency"
	"nexus/internal/platform"
	"nexus/internal/runs"
)

type fakeDealSource struct{ deals []mockcrm.RawDeal }

func (f *fakeDealSource) PollDeals(_ context.Context, since time.Time) ([]mockcrm.RawDeal, error) {
	var out []mockcrm.RawDeal
	for _, d := range f.deals {
		if t, _ := time.Parse(time.RFC3339Nano, d.UpdatedAt); t.After(since) {
			out = append(out, d)
		}
	}
	return out, nil
}

// orderSink records every write across entity types, in order.
type orderSink struct {
	writes  []string
	failOpp error
}

func (o *orderSink) UpsertContact(_ context.Context, c salesforce.RawContact) error {
	o.writes = append(o.writes, "contact:"+c.NexusExternalID)
	return nil
}

func (o *orderSink) UpsertLead(_ context.Context, l salesforce.RawLead) error {
	o.writes = append(o.writes, "lead:"+l.NexusExternalID)
	return nil
}

func (o *orderSink) UpsertOpportunity(_ context.Context, d salesforce.RawOpportunity) error {
	if o.failOpp != nil {
		return o.failOpp
	}
	o.writes = append(o.writes, "deal:"+d.NexusExternalID)
	return nil
}

func deal(id, contactID, updatedAt string) mockcrm.RawDeal {
	return mockcrm.RawDeal{
		ID: id, Title: "Deal " + id, Value: 100, Stage: "Lead In", ContactID: contactID,
		ExpectedCloseDate: "2026-12-31", UpdatedAt: updatedAt,
	}
}

func newDealsWorkflow(contacts []mockcrm.RawContact, deals []mockcrm.RawDeal, sink *orderSink) (*SyncDealsWorkflow, *SalesforceContactsWorkflow, platform.CursorStore, *runs.MemoryStore) {
	cursors := platform.NewMemoryCursorStore()
	store := runs.NewMemoryStore()
	deps := Deps{
		Cursors: cursors,
		Ledger:  idempotency.NewMemoryLedger(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Runs:    store,
		Retry:   platform.RetryPolicy{MaxAttempts: 2, BaseDelay: time.Millisecond},
	}
	cw := &SalesforceContactsWorkflow{Deps: deps, Source: &fakeSource{contacts: contacts}, Sink: sink}
	dw := &SyncDealsWorkflow{Deps: deps, Source: &fakeDealSource{deals: deals}, Sink: sink, Contacts: cw}
	return dw, cw, cursors, store
}

// A deal whose contact hasn't been polled yet must still arrive after it.
func TestSyncDeals_SyncsContactBeforeDeal(t *testing.T) {
	sink := &orderSink{}
	dw, _, cursors, _ := newDealsWorkflow(
		[]mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)},
		[]mockcrm.RawDeal{deal("d1", "c1", ts2)},
		sink,
	)

	if err := dw.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{"contact:c1", "deal:d1"}
	if len(sink.writes) != 2 || sink.writes[0] != want[0] || sink.writes[1] != want[1] {
		t.Fatalf("writes = %v, want %v", sink.writes, want)
	}
	if c, _ := cursors.Get(context.Background(), DealsCursorKey); !c.Equal(mustTime(t, ts2)) {
		t.Errorf("cursor = %v", c)
	}
}

func TestSyncDeals_DoesNotResyncAnAlreadySyncedContact(t *testing.T) {
	sink := &orderSink{}
	dw, cw, _, _ := newDealsWorkflow(
		[]mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)},
		[]mockcrm.RawDeal{deal("d1", "c1", ts2), deal("d2", "c1", ts2)},
		sink,
	)
	if err := cw.Run(context.Background()); err != nil { // contacts workflow already ran
		t.Fatal(err)
	}
	if err := dw.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	contactWrites := 0
	for _, w := range sink.writes {
		if w == "contact:c1" {
			contactWrites++
		}
	}
	if contactWrites != 1 || len(sink.writes) != 3 {
		t.Errorf("writes = %v, want contact written once plus two deals", sink.writes)
	}
}

func TestSyncDeals_MissingContactBlocksDealAndFreezesCursor(t *testing.T) {
	sink := &orderSink{}
	dw, _, cursors, store := newDealsWorkflow(nil, []mockcrm.RawDeal{deal("d1", "ghost", ts1)}, sink)

	if err := dw.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.writes) != 0 {
		t.Errorf("writes = %v, want none", sink.writes)
	}
	list, _ := store.List(context.Background())
	if len(list) != 1 || list[0].Status != runs.StatusTargetError {
		t.Fatalf("runs = %+v", list)
	}
	if c, _ := cursors.Get(context.Background(), DealsCursorKey); !c.IsZero() {
		t.Errorf("cursor = %v, want frozen", c)
	}
}

func TestSyncDeals_PushFailureRetriedNextCycle(t *testing.T) {
	sink := &orderSink{failOpp: errors.New("sf down")}
	dw, _, _, _ := newDealsWorkflow(
		[]mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)},
		[]mockcrm.RawDeal{deal("d1", "c1", ts2)},
		sink,
	)
	if err := dw.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	sink.failOpp = nil
	if err := dw.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got := sink.writes; len(got) != 2 || got[1] != "deal:d1" {
		t.Errorf("writes = %v, want contact once then deal", got)
	}
}

func TestSyncLeads_PushesAndDedupes(t *testing.T) {
	sink := &orderSink{}
	cursors := platform.NewMemoryCursorStore()
	store := runs.NewMemoryStore()
	lw := &SyncLeadsWorkflow{
		Deps: Deps{
			Cursors: cursors, Ledger: idempotency.NewMemoryLedger(), Runs: store,
			Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		},
		Source: leadSource{{ID: "l1", Name: "Dana Whitfield", Email: "dana@x.io", Source: "Web", Status: "New", UpdatedAt: ts1}},
		Sink:   sink,
	}
	ctx := context.Background()
	if err := lw.Run(ctx); err != nil {
		t.Fatal(err)
	}
	cursors.Set(ctx, LeadsCursorKey, time.Time{})
	if err := lw.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sink.writes) != 1 || sink.writes[0] != "lead:l1" {
		t.Errorf("writes = %v", sink.writes)
	}
	got := statuses(t, store)
	if len(got) != 2 || got[1] != runs.StatusSkippedIdempotent {
		t.Errorf("statuses = %v", got)
	}
}

type leadSource []mockcrm.RawLead

func (l leadSource) PollLeads(_ context.Context, since time.Time) ([]mockcrm.RawLead, error) {
	var out []mockcrm.RawLead
	for _, x := range l {
		if t, _ := time.Parse(time.RFC3339Nano, x.UpdatedAt); t.After(since) {
			out = append(out, x)
		}
	}
	return out, nil
}
