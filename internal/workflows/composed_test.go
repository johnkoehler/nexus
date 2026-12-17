package workflows

import (
	"context"
	"io"
	"log/slog"
	"strings"
	"testing"
	"time"

	"nexus/internal/composer"
	"nexus/internal/composer/blocks"
	"nexus/internal/connectors/mockcrm"
	"nexus/internal/idempotency"
	"nexus/internal/platform"
	"nexus/internal/runs"
)

// salesforceContactsFlow is salesforce/sync_contacts expressed as data
// (minus its prepare/echo steps, which composed flows don't support yet).
func salesforceContactsFlow() composer.Flow {
	return composer.Flow{
		ID: "composed/sync_contacts",
		Nodes: []composer.Node{
			{ID: "src", Block: "mockcrm.contacts.source"},
			{ID: "m1", Block: "mockcrm.contact.to_canonical"},
			{ID: "m2", Block: "salesforce.contact.from_canonical"},
			{ID: "dst", Block: "salesforce.contact.target"},
		},
		Edges: []composer.Edge{{From: "src", To: "m1"}, {From: "m1", To: "m2"}, {From: "m2", To: "dst"}},
	}
}

func newComposed(t *testing.T, source *fakeSource, sink *fakeSink) (*ComposedWorkflow, platform.CursorStore, *runs.MemoryStore) {
	t.Helper()
	reg := composer.NewRegistry()
	for _, b := range []composer.Block{
		blocks.MockCRMContactsSource{Client: source},
		blocks.MockCRMContactToCanonical{},
		blocks.SalesforceContactFromCanonical{},
		blocks.SalesforceContactTarget{Client: sink},
	} {
		if err := reg.Register(b); err != nil {
			t.Fatal(err)
		}
	}
	cursors, store := platform.NewMemoryCursorStore(), runs.NewMemoryStore()
	w, err := Compose(Deps{
		Cursors: cursors,
		Ledger:  idempotency.NewMemoryLedger(),
		Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
		Runs:    store,
		Retry:   platform.RetryPolicy{MaxAttempts: 3, BaseDelay: time.Millisecond},
	}, salesforceContactsFlow(), reg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}
	return w, cursors, store
}

func runOnce(t *testing.T, w Workflow, store *runs.MemoryStore) []runs.Record {
	t.Helper()
	if err := w.Run(context.Background()); err != nil {
		t.Fatalf("%s Run: %v", w.ID(), err)
	}
	list, _ := store.List(context.Background())
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 { // oldest first
		list[i], list[j] = list[j], list[i]
	}
	return list
}

// TestComposed_MatchesHandWrittenWorkflow is the safety net for the composer:
// the flow must produce the same run records and the same writes as
// salesforce/sync_contacts for the same inputs.
func TestComposed_MatchesHandWrittenWorkflow(t *testing.T) {
	fixtures := func() *fakeSource {
		return &fakeSource{contacts: []mockcrm.RawContact{
			contact("c1", "Ada Lovelace", "ada@example.com", ts1),
			contact("c2", "Grace Hopper", "grace@example.com", ts2),
			contact("c3", "", "nobody@example.com", ts2), // fails mapping
		}}
	}

	hSink, cSink := &fakeSink{}, &fakeSink{}
	hand, hCursors, hStore := newTestWorkflow(fixtures(), hSink)
	comp, cCursors, cStore := newComposed(t, fixtures(), cSink)

	// Two cycles each: the second must dedupe through the ledger.
	var hRecs, cRecs []runs.Record
	for range 2 {
		hRecs = runOnce(t, hand, hStore)
		cRecs = runOnce(t, comp, cStore)
	}

	// Guard against a vacuous comparison: the fixtures must exercise success
	// and a mapping failure.
	var got []runs.Status
	for _, r := range hRecs {
		got = append(got, r.Status)
	}
	if len(got) < 3 || got[0] != runs.StatusSynced || got[1] != runs.StatusSynced || got[2] != runs.StatusValidationFailed {
		t.Fatalf("hand-written statuses = %v, want SYNCED, SYNCED, VALIDATION_FAILED first", got)
	}
	if len(hRecs) != len(cRecs) {
		t.Fatalf("record count: hand %d, composed %d", len(hRecs), len(cRecs))
	}
	for i := range hRecs {
		h, c := hRecs[i], cRecs[i]
		if h.Status != c.Status || h.ExternalID != c.ExternalID || h.SourceSystem != c.SourceSystem ||
			h.SourcePayload != c.SourcePayload || h.CanonicalPayload != c.CanonicalPayload ||
			h.TargetPayload != c.TargetPayload || h.Error != c.Error || !h.Cursor.Equal(c.Cursor) {
			t.Errorf("record %d differs:\n hand     %+v\n composed %+v", i, h, c)
		}
		// Keys differ only in the workflow id prefix.
		if strings.TrimPrefix(h.IdempotencyKey, SalesforceContactsWorkflowID) !=
			strings.TrimPrefix(c.IdempotencyKey, "composed/sync_contacts") {
			t.Errorf("record %d idempotency key: hand %q, composed %q", i, h.IdempotencyKey, c.IdempotencyKey)
		}
	}
	if len(hSink.pushed) != len(cSink.pushed) {
		t.Fatalf("pushes: hand %d, composed %d", len(hSink.pushed), len(cSink.pushed))
	}
	for i := range hSink.pushed {
		if hSink.pushed[i] != cSink.pushed[i] {
			t.Errorf("push %d: hand %+v, composed %+v", i, hSink.pushed[i], cSink.pushed[i])
		}
	}

	hc, _ := hCursors.Get(context.Background(), SalesforceContactsCursorKey)
	cc, _ := cCursors.Get(context.Background(), comp.CursorKey())
	if !hc.Equal(cc) {
		t.Errorf("cursor: hand %v, composed %v", hc, cc)
	}
	if comp.Schema() != "contact.v1" || comp.CursorKey() != "composer:composed/sync_contacts" {
		t.Errorf("identity: schema %q cursor %q", comp.Schema(), comp.CursorKey())
	}
}

func TestComposed_ReplayAndPreviewMatchHandWritten(t *testing.T) {
	src := &fakeSource{}
	hand, _, _ := newTestWorkflow(src, &fakeSink{})
	comp, _, _ := newComposed(t, src, &fakeSink{})
	payload := `{"id":"c9","name":"Edsger Dijkstra","email":"e@example.com","company":"Acme","notes":[],"updatedAt":"` + ts1 + `"}`

	hp, err := hand.PreviewJSON(payload)
	if err != nil {
		t.Fatal(err)
	}
	cp, err := comp.PreviewJSON(payload)
	if err != nil {
		t.Fatal(err)
	}
	if hp.CanonicalJSON != cp.CanonicalJSON || hp.TargetJSON != cp.TargetJSON {
		t.Errorf("preview differs:\n hand     %+v\n composed %+v", hp, cp)
	}

	rec, err := comp.ReplayJSON(context.Background(), payload)
	if err != nil || rec.Status != runs.StatusSynced || rec.ExternalID != "c9" {
		t.Errorf("replay = %+v, %v", rec, err)
	}
}

func TestCompose_RejectsInvalidFlow(t *testing.T) {
	reg := composer.NewRegistry()
	if _, err := Compose(Deps{}, salesforceContactsFlow(), reg); err == nil {
		t.Fatal("expected a validation error for unregistered blocks")
	}
}
