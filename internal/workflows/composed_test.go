package workflows

import (
	"context"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nexus/internal/composer"
	"nexus/internal/composer/blocks"
	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	"nexus/internal/idempotency"
	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/xref"
)

// salesforceContactsFlow is salesforce/sync_contacts expressed as data
// (minus its prepare/echo steps, which composed flows don't support yet).
func salesforceContactsFlow() composer.Flow {
	f := blocks.SampleContactsFlow()
	f.ID = "composed/sync_contacts"
	return f
}

func newComposed(t *testing.T, source *fakeSource, sink *fakeSink) (*ComposedWorkflow, platform.CursorStore, *runs.MemoryStore) {
	t.Helper()
	reg := composer.NewRegistry()
	if err := blocks.Register(reg, blocks.Clients{MockCRMRead: source, SalesforceWrite: sink}); err != nil {
		t.Fatal(err)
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

func newSet(t *testing.T, onCreate func(context.Context, string) error) (*ComposedSet, *composer.SQLiteStore) {
	t.Helper()
	db, err := platform.OpenDB(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	store := composer.NewSQLiteStore(db, platform.RealClock{})
	reg := composer.NewRegistry()
	if err := blocks.Register(reg, blocks.Clients{MockCRMRead: &fakeSource{}, SalesforceWrite: &fakeSink{}}); err != nil {
		t.Fatal(err)
	}
	return NewComposedSet(Deps{}, store, reg, []string{SalesforceContactsWorkflowID}, onCreate), store
}

func TestComposedSet_Load(t *testing.T) {
	ctx := context.Background()
	set, store := newSet(t, nil)

	good := blocks.SampleContactsFlow()
	clash := blocks.SampleContactsFlow()
	clash.ID = SalesforceContactsWorkflowID
	draft := composer.Flow{ID: "composed/draft", Nodes: []composer.Node{{ID: "s", Block: "mockcrm.contacts.source"}}}
	for _, f := range []composer.Flow{good, clash, draft} {
		if err := store.Save(ctx, f); err != nil {
			t.Fatal(err)
		}
	}

	skipped, err := set.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := set.Workflows(); len(got) != 1 || got[0].ID() != good.ID {
		t.Fatalf("live = %v, want only %s", got, good.ID)
	}
	if len(skipped) != 2 {
		t.Fatalf("skipped = %+v, want the id clash and the draft", skipped)
	}
}

func TestComposedSet_SaveSwapsLiveWorkflow(t *testing.T) {
	ctx := context.Background()
	var created []string
	set, store := newSet(t, func(_ context.Context, id string) error { created = append(created, id); return nil })

	f := blocks.SampleContactsFlow()
	res, err := set.Save(ctx, f)
	if err != nil || !res.Live || len(res.Problems) != 0 {
		t.Fatalf("Save valid = %+v, %v", res, err)
	}
	if !set.IsLive(f.ID) || len(created) != 1 || created[0] != f.ID {
		t.Fatalf("live=%v created=%v", set.IsLive(f.ID), created)
	}

	// Saving again is an update, not a creation.
	if _, err := set.Save(ctx, f); err != nil || len(created) != 1 {
		t.Fatalf("second save: err=%v created=%v", err, created)
	}

	// Breaking the flow keeps it as a draft but takes it off the air.
	broken := f
	broken.Edges = broken.Edges[:1]
	res, err = set.Save(ctx, broken)
	if err != nil || res.Live || !res.Saved || len(res.Problems) == 0 {
		t.Fatalf("Save broken = %+v, %v", res, err)
	}
	if set.IsLive(f.ID) {
		t.Error("an invalid flow must not stay live")
	}
	if _, ok, _ := store.Get(ctx, f.ID); !ok {
		t.Error("the draft should still be stored")
	}

	// Built-in ids are refused and nothing is stored.
	clash := f
	clash.ID = SalesforceContactsWorkflowID
	res, err = set.Save(ctx, clash)
	if err != nil || res.Live || res.Saved || len(res.Problems) != 1 {
		t.Fatalf("Save clash = %+v, %v", res, err)
	}
	if _, ok, _ := store.Get(ctx, clash.ID); ok {
		t.Error("a clashing flow must not be stored")
	}

	// Delete removes both.
	if _, err := set.Save(ctx, f); err != nil {
		t.Fatal(err)
	}
	if err := set.Delete(ctx, f.ID); err != nil || set.IsLive(f.ID) {
		t.Fatalf("Delete: err=%v live=%v", err, set.IsLive(f.ID))
	}
}

func TestComposedSet_Preview(t *testing.T) {
	set, _ := newSet(t, nil)
	p, err := set.Preview(blocks.SampleContactsFlow(), `{"id":"c9","name":"Edsger Dijkstra","email":"e@example.com","notes":[],"updatedAt":"`+ts1+`"}`)
	if err != nil || !strings.Contains(p.TargetJSON, "Dijkstra") || p.IdempotencyKey == "" {
		t.Fatalf("Preview = %+v, %v", p, err)
	}
	if _, err := set.Preview(composer.Flow{ID: "x/y"}, "{}"); err == nil {
		t.Error("previewing an invalid flow should fail")
	}
}

func TestGraph(t *testing.T) {
	comp, _, _ := newComposed(t, &fakeSource{}, &fakeSink{})
	g := GraphOf(comp)
	wantKinds := []string{NodeSource, NodeMapper, NodeMapper, NodeTarget}
	if len(g.Nodes) != len(wantKinds) || len(g.Edges) != len(wantKinds)-1 {
		t.Fatalf("graph = %+v", g)
	}
	for i, k := range wantKinds {
		if g.Nodes[i].Kind != k {
			t.Errorf("node %d kind = %s, want %s", i, g.Nodes[i].Kind, k)
		}
	}
	if g.Edges[0].Label != "mockcrm.contact" || g.Edges[1].Label != "contact.v1" || g.Edges[2].Label != "salesforce.contact" {
		t.Errorf("edge labels = %+v", g.Edges)
	}

	// Hand-written workflows get an approximation from Describe().
	hand, _, _ := newTestWorkflow(&fakeSource{}, &fakeSink{})
	hg := GraphOf(hand)
	if hg.Nodes[0].Kind != NodeSource || hg.Nodes[len(hg.Nodes)-1].Kind != NodeTarget || len(hg.Nodes) < 3 {
		t.Errorf("hand-written graph = %+v", hg)
	}
}

// reverseContactsFlow is mockcrm/sync_contacts as data (minus its Account
// linking): Salesforce contacts -> contact.v1 -> Mock CRM contacts.
func reverseContactsFlow() composer.Flow {
	return composer.Flow{
		ID: "composed/sf_to_crm",
		Nodes: []composer.Node{
			{ID: "src", Block: "salesforce.contacts.source"},
			{ID: "m1", Block: "salesforce.contact.to_canonical"},
			{ID: "m2", Block: "mockcrm.contact.from_canonical"},
			{ID: "dst", Block: "mockcrm.contact.target"},
		},
		Edges: []composer.Edge{{From: "src", To: "m1"}, {From: "m1", To: "m2"}, {From: "m2", To: "dst"}},
	}
}

// The reverse direction needs its own blocks (a Salesforce source and mapper, a
// Mock CRM mapper and target with xref linking). The composed flow must behave
// like the hand-written workflow: create, link by email, update in place, skip
// contacts Nexus wrote to Salesforce, and reject unmappable ones.
func TestComposed_ReverseFlowMatchesHandWrittenMockCRMContacts(t *testing.T) {
	t1, t2 := mustTime(t, ts1), mustTime(t, ts2)
	echo := sfContact("003E", "Echo", "Contact", "echo@example.com", t1)
	echo.NexusExternalID = "c9"
	fixtures := func() *fakeSFSource {
		return &fakeSFSource{contacts: []salesforce.RawContact{
			sfContact("003A", "Ada", "Lovelace", "ada@example.com", t1),
			sfContact("003H", "Hermione", "Granger", "HERMIONE@ministry.test", t1),
			echo,
			sfContact("003V", "No", "", "", t1), // fails mapping
		}}
	}
	seed := mockcrm.RawContact{ID: "c1", Name: "H. Granger", Email: "hermione@ministry.test", Company: "Ministry"}

	hSrc, hCRM := fixtures(), newFakeCRM(seed)
	hand, hX, hStore := newMockCRMWorkflow(t, hSrc, hCRM)

	cSrc, cCRM := fixtures(), newFakeCRM(seed)
	cX := xref.NewMemoryStore()
	reg := composer.NewRegistry()
	if err := blocks.Register(reg, blocks.Clients{SalesforceRead: cSrc, MockCRMWrite: cCRM, XRef: cX}); err != nil {
		t.Fatal(err)
	}
	cDeps, _, cStore := testDeps()
	comp, err := Compose(cDeps, reverseContactsFlow(), reg)
	if err != nil {
		t.Fatalf("Compose: %v", err)
	}

	ctx := context.Background()
	for cycle := 0; cycle < 3; cycle++ {
		if cycle == 1 { // an edit in Salesforce
			hSrc.contacts[0].LastName, hSrc.contacts[0].SystemModstamp = "King", t2
			cSrc.contacts[0].LastName, cSrc.contacts[0].SystemModstamp = "King", t2
		}
		if err := hand.Run(ctx); err != nil {
			t.Fatal(err)
		}
		if err := comp.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}

	hRecs, cRecs := recordsOldestFirst(hStore), recordsOldestFirst(cStore)
	var got []runs.Status
	for _, r := range hRecs {
		got = append(got, r.Status)
	}
	want := []runs.Status{runs.StatusSynced, runs.StatusSynced, runs.StatusSkippedOrigin, runs.StatusValidationFailed, runs.StatusSynced}
	if len(got) != len(want) {
		t.Fatalf("hand-written statuses = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("hand-written statuses = %v, want %v", got, want)
		}
	}
	if len(cRecs) != len(hRecs) {
		t.Fatalf("records: hand %d, composed %d", len(hRecs), len(cRecs))
	}
	for i := range hRecs {
		h, c := hRecs[i], cRecs[i]
		if h.Status != c.Status || h.ExternalID != c.ExternalID || h.SourceSystem != c.SourceSystem ||
			h.SourcePayload != c.SourcePayload || h.CanonicalPayload != c.CanonicalPayload ||
			h.TargetPayload != c.TargetPayload || !h.Cursor.Equal(c.Cursor) {
			t.Errorf("record %d differs:\n hand     %+v\n composed %+v", i, h, c)
		}
		if h.Status == runs.StatusSkippedOrigin && !strings.Contains(c.Error, "written by Nexus") {
			t.Errorf("skip reason lost: %q", c.Error)
		}
	}
	if strings.Join(hCRM.calls, ",") != strings.Join(cCRM.calls, ",") {
		t.Errorf("Mock CRM calls: hand %v, composed %v", hCRM.calls, cCRM.calls)
	}
	for _, id := range []string{"003A", "003H"} {
		hi, _, _ := hX.Target(ctx, xref.Ref{System: "salesforce", ID: id}, "mockcrm")
		ci, _, _ := cX.Target(ctx, xref.Ref{System: "salesforce", ID: id}, "mockcrm")
		if hi == "" || hi != ci {
			t.Errorf("xref for %s: hand %q, composed %q", id, hi, ci)
		}
	}
}

func recordsOldestFirst(store *runs.MemoryStore) []runs.Record {
	list, _ := store.List(context.Background())
	for i, j := 0, len(list)-1; i < j; i, j = i+1, j-1 {
		list[i], list[j] = list[j], list[i]
	}
	return list
}
