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

const (
	ts1 = "2026-12-14T08:00:00.000Z"
	ts2 = "2026-12-14T09:00:00.000Z"
)

func mustTime(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// fakeSource mimics Mock CRM's strict updated_since filter.
type fakeSource struct {
	contacts []mockcrm.RawContact
	failures int // PollContacts fails this many times with a retryable error first
	calls    int
}

func (f *fakeSource) GetContact(_ context.Context, id string) (mockcrm.RawContact, error) {
	for _, c := range f.contacts {
		if c.ID == id {
			return c, nil
		}
	}
	return mockcrm.RawContact{}, &mockcrm.APIError{Status: 404, Code: "not_found", Message: "no such contact"}
}

func (f *fakeSource) PollContacts(_ context.Context, since time.Time) ([]mockcrm.RawContact, error) {
	f.calls++
	if f.failures > 0 {
		f.failures--
		return nil, &mockcrm.APIError{Status: 503, Code: "unavailable", Message: "try later"}
	}
	var out []mockcrm.RawContact
	for _, c := range f.contacts {
		if t, _ := time.Parse(time.RFC3339Nano, c.UpdatedAt); t.After(since) {
			out = append(out, c)
		}
	}
	return out, nil
}

type fakeSink struct {
	pushed  []salesforce.RawContact
	failFor map[string]error // keyed by external ID
}

func (f *fakeSink) UpsertContact(_ context.Context, c salesforce.RawContact) error {
	if err, ok := f.failFor[c.NexusExternalID]; ok {
		return err
	}
	f.pushed = append(f.pushed, c)
	return nil
}

func newTestWorkflow(source *fakeSource, sink *fakeSink) (*SalesforceContactsWorkflow, platform.CursorStore, *runs.MemoryStore) {
	cursors := platform.NewMemoryCursorStore()
	store := runs.NewMemoryStore()
	return &SalesforceContactsWorkflow{
		Deps: Deps{
			Cursors: cursors,
			Ledger:  idempotency.NewMemoryLedger(),
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			Runs:    store,
			Retry:   platform.RetryPolicy{MaxAttempts: 3, BaseDelay: time.Millisecond},
		},
		Source: source,
		Sink:   sink,
	}, cursors, store
}

func contact(id, name, email, updatedAt string) mockcrm.RawContact {
	return mockcrm.RawContact{ID: id, Name: name, Email: email, Company: "Acme", Notes: []string{}, UpdatedAt: updatedAt}
}

func statuses(t *testing.T, store runs.Store) []runs.Status {
	t.Helper()
	list, _ := store.List(context.Background())
	var out []runs.Status
	for i := len(list) - 1; i >= 0; i-- { // oldest first
		out = append(out, list[i].Status)
	}
	return out
}

func TestSync_PushesNewContactsAndAdvancesCursor(t *testing.T) {
	source := &fakeSource{contacts: []mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)}}
	sink := &fakeSink{}
	wf, cursors, _ := newTestWorkflow(source, sink)

	if err := wf.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(sink.pushed) != 1 || sink.pushed[0].Email != "ada@example.com" || sink.pushed[0].NexusExternalID != "c1" {
		t.Fatalf("pushed = %+v", sink.pushed)
	}
	cursor, _ := cursors.Get(context.Background(), SalesforceContactsCursorKey)
	if !cursor.Equal(mustTime(t, ts1)) {
		t.Errorf("cursor = %v, want %v", cursor, ts1)
	}
}

// Scenario 2 from AGENTS.md: reset the cursor and already-synced records
// must resolve to SKIPPED_IDEMPOTENT instead of being written again.
func TestSync_CursorResetResolvesToSkippedIdempotent(t *testing.T) {
	source := &fakeSource{contacts: []mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)}}
	sink := &fakeSink{}
	wf, cursors, store := newTestWorkflow(source, sink)
	ctx := context.Background()

	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if err := cursors.Set(ctx, SalesforceContactsCursorKey, time.Time{}); err != nil { // "Reset Cursor"
		t.Fatal(err)
	}
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}

	if len(sink.pushed) != 1 {
		t.Errorf("pushed %d times, want 1", len(sink.pushed))
	}
	got := statuses(t, store)
	if len(got) != 2 || got[0] != runs.StatusSynced || got[1] != runs.StatusSkippedIdempotent {
		t.Errorf("statuses = %v, want [SYNCED SKIPPED_IDEMPOTENT]", got)
	}
}

func TestSync_TouchWithoutContentChangeIsSkippedButRealEditIsPushed(t *testing.T) {
	source := &fakeSource{contacts: []mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)}}
	sink := &fakeSink{}
	wf, _, _ := newTestWorkflow(source, sink)
	ctx := context.Background()

	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}

	// Only updatedAt changes: same content hash.
	source.contacts[0].UpdatedAt = ts2
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sink.pushed) != 1 {
		t.Fatalf("pushed %d after a no-op touch, want 1", len(sink.pushed))
	}

	// A real edit changes the hash.
	source.contacts[0].Phone = "555-0100"
	source.contacts[0].UpdatedAt = "2026-12-14T10:00:00.000Z"
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sink.pushed) != 2 {
		t.Fatalf("pushed %d after a real edit, want 2", len(sink.pushed))
	}
}

func TestSync_UnmappableContactIsRecordedAndCursorMovesPast(t *testing.T) {
	source := &fakeSource{contacts: []mockcrm.RawContact{
		contact("c1", "No Email", "", ts1), // fails Validate
		contact("c2", "Grace Hopper", "grace@example.com", ts2),
	}}
	sink := &fakeSink{}
	wf, cursors, store := newTestWorkflow(source, sink)

	if err := wf.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.pushed) != 1 || sink.pushed[0].NexusExternalID != "c2" {
		t.Errorf("pushed = %+v, want only c2", sink.pushed)
	}
	got := statuses(t, store)
	if len(got) != 2 || got[0] != runs.StatusValidationFailed || got[1] != runs.StatusSynced {
		t.Errorf("statuses = %v", got)
	}
	cursor, _ := cursors.Get(context.Background(), SalesforceContactsCursorKey)
	if !cursor.Equal(mustTime(t, ts2)) {
		t.Errorf("cursor = %v, want %v (poison record must not block it)", cursor, ts2)
	}
}

func TestSync_FreezesCursorOnPushFailureButKeepsProcessing(t *testing.T) {
	source := &fakeSource{contacts: []mockcrm.RawContact{
		contact("c1", "Ada Lovelace", "ada@example.com", ts1),
		contact("c2", "Grace Hopper", "grace@example.com", ts2),
	}}
	sink := &fakeSink{failFor: map[string]error{"c1": errors.New("boom")}}
	wf, cursors, _ := newTestWorkflow(source, sink)

	if err := wf.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.pushed) != 1 || sink.pushed[0].NexusExternalID != "c2" {
		t.Fatalf("pushed = %+v, want only c2", sink.pushed)
	}
	cursor, _ := cursors.Get(context.Background(), SalesforceContactsCursorKey)
	if !cursor.IsZero() {
		t.Errorf("cursor = %v, want zero (frozen before the failed record)", cursor)
	}

	// Next cycle: c1 retried and succeeds, c2 deduped by the ledger.
	sink.failFor = nil
	if err := wf.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(sink.pushed) != 2 {
		t.Errorf("pushed %d total, want 2 (c2 must not be re-pushed)", len(sink.pushed))
	}
	cursor, _ = cursors.Get(context.Background(), SalesforceContactsCursorKey)
	if !cursor.Equal(mustTime(t, ts2)) {
		t.Errorf("cursor = %v, want %v", cursor, ts2)
	}
}

func TestSync_RetriesTransientPollErrors(t *testing.T) {
	source := &fakeSource{
		contacts: []mockcrm.RawContact{contact("c1", "Ada Lovelace", "ada@example.com", ts1)},
		failures: 2,
	}
	sink := &fakeSink{}
	wf, _, _ := newTestWorkflow(source, sink)

	if err := wf.Run(context.Background()); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if source.calls != 3 || len(sink.pushed) != 1 {
		t.Errorf("calls = %d, pushed = %d; want 3, 1", source.calls, len(sink.pushed))
	}

	source.failures = 10
	wf.Cursors.Set(context.Background(), SalesforceContactsCursorKey, time.Time{})
	if err := wf.Run(context.Background()); err == nil {
		t.Errorf("Run succeeded despite persistent poll failure")
	}
}

func TestSync_Replay_BypassesLedger(t *testing.T) {
	sink := &fakeSink{}
	wf, _, _ := newTestWorkflow(&fakeSource{}, sink)
	raw := contact("c1", "Ada Lovelace", "ada@example.com", ts1)

	for range 2 {
		rec := wf.Replay(context.Background(), raw)
		if rec.Status != runs.StatusSynced {
			t.Fatalf("Replay status = %q, want SYNCED", rec.Status)
		}
	}
	if len(sink.pushed) != 2 {
		t.Errorf("pushed %d, want 2 (replay ignores the ledger)", len(sink.pushed))
	}
}
