package workflows

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	"nexus/internal/runs"
	"nexus/internal/xref"
)

type fakeSFSource struct{ contacts []salesforce.RawContact }

func (f *fakeSFSource) PollContacts(_ context.Context, since time.Time) ([]salesforce.RawContact, error) {
	var out []salesforce.RawContact
	for _, c := range f.contacts {
		if c.SystemModstamp.After(since) {
			out = append(out, c)
		}
	}
	return out, nil
}

// fakeCRM mimics Mock CRM: server-assigned IDs, unique emails, 404 on unknown IDs.
type fakeCRM struct {
	byID  map[string]mockcrm.RawContact
	n     int
	calls []string
}

func newFakeCRM(seed ...mockcrm.RawContact) *fakeCRM {
	f := &fakeCRM{byID: map[string]mockcrm.RawContact{}}
	for _, c := range seed {
		f.byID[c.ID] = c
	}
	return f
}

func (f *fakeCRM) CreateContact(_ context.Context, w mockcrm.ContactWrite) (mockcrm.RawContact, error) {
	f.n++
	c := mockcrm.RawContact{ID: "new" + string(rune('0'+f.n)), Name: w.Name, Email: w.Email, Phone: w.Phone, Company: w.Company, OrganisationID: w.OrganisationID}
	f.byID[c.ID] = c
	f.calls = append(f.calls, "create "+c.ID)
	return c, nil
}

func (f *fakeCRM) UpdateContact(_ context.Context, id string, w mockcrm.ContactWrite) (mockcrm.RawContact, error) {
	c, ok := f.byID[id]
	if !ok {
		return mockcrm.RawContact{}, &mockcrm.APIError{Status: http.StatusNotFound, Code: "not_found"}
	}
	c.Name, c.Email, c.Phone = w.Name, w.Email, w.Phone // notes untouched
	if w.Company != "" {
		c.Company = w.Company
	}
	if w.OrganisationID != "" {
		c.OrganisationID = w.OrganisationID
	}
	f.byID[id] = c
	f.calls = append(f.calls, "update "+id)
	return c, nil
}

func (f *fakeCRM) FindContactByEmail(_ context.Context, email string) (mockcrm.RawContact, bool, error) {
	for _, c := range f.byID {
		if strings.EqualFold(c.Email, email) {
			return c, true, nil
		}
	}
	return mockcrm.RawContact{}, false, nil
}

func sfContact(id, first, last, email string, at time.Time) salesforce.RawContact {
	return salesforce.RawContact{ID: id, FirstName: first, LastName: last, Email: email, SystemModstamp: at}
}

func newMockCRMWorkflow(t *testing.T, src *fakeSFSource, crmSink *fakeCRM) (*MockCRMContactsWorkflow, *xref.MemoryStore, *runs.MemoryStore) {
	deps, _, store := testDeps()
	x := xref.NewMemoryStore()
	deps.XRef = x
	return &MockCRMContactsWorkflow{Deps: deps, Source: src, Sink: crmSink}, x, store
}

func TestMockCRMContacts_CreatesLinksThenUpdatesInPlace(t *testing.T) {
	t0 := mustTime(t, ts1)
	src := &fakeSFSource{contacts: []salesforce.RawContact{sfContact("003A", "Ada", "Lovelace", "ada@example.com", t0)}}
	crm := newFakeCRM()
	wf, x, _ := newMockCRMWorkflow(t, src, crm)
	ctx := context.Background()

	if wf.ID() != "mockcrm/sync_contacts" {
		t.Fatal(wf.ID())
	}
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if got := crm.byID["new1"]; got.Name != "Ada Lovelace" || got.Email != "ada@example.com" {
		t.Fatalf("created = %+v", got)
	}
	if id, ok, _ := x.Target(ctx, xref.Ref{System: "salesforce", ID: "003A"}, "mockcrm"); !ok || id != "new1" {
		t.Fatalf("xref = %q %v", id, ok)
	}

	// Salesforce edit: the linked contact is updated, not duplicated.
	src.contacts[0].LastName = "King"
	src.contacts[0].SystemModstamp = mustTime(t, ts2)
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(crm.byID) != 1 || crm.byID["new1"].Name != "Ada King" || strings.Join(crm.calls, ",") != "create new1,update new1" {
		t.Fatalf("calls=%v byID=%+v", crm.calls, crm.byID)
	}
}

func TestMockCRMContacts_LinksExistingContactByEmailAndKeepsItsCompany(t *testing.T) {
	src := &fakeSFSource{contacts: []salesforce.RawContact{sfContact("003A", "Hermione", "Granger", "HERMIONE@ministry.test", mustTime(t, ts1))}}
	crm := newFakeCRM(mockcrm.RawContact{ID: "c1", Name: "H. Granger", Email: "hermione@ministry.test", Company: "Ministry"})
	wf, x, _ := newMockCRMWorkflow(t, src, crm)
	ctx := context.Background()

	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(crm.byID) != 1 || crm.byID["c1"].Name != "Hermione Granger" || crm.byID["c1"].Company != "Ministry" {
		t.Fatalf("byID = %+v", crm.byID)
	}
	if id, _, _ := x.Target(ctx, xref.Ref{System: "salesforce", ID: "003A"}, "mockcrm"); id != "c1" {
		t.Fatalf("link = %q", id)
	}
}

func TestMockCRMContacts_RecreatesContactDeletedInCRM(t *testing.T) {
	src := &fakeSFSource{contacts: []salesforce.RawContact{sfContact("003A", "Ada", "Lovelace", "ada@example.com", mustTime(t, ts1))}}
	crm := newFakeCRM()
	wf, _, _ := newMockCRMWorkflow(t, src, crm)
	ctx := context.Background()
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	delete(crm.byID, "new1")
	src.contacts[0].Phone, src.contacts[0].SystemModstamp = "555", mustTime(t, ts2)
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if c, ok := crm.byID["new2"]; !ok || c.Phone != "555" {
		t.Fatalf("byID = %+v", crm.byID)
	}
}

func TestMockCRMContacts_SkipsContactsNexusWroteToSalesforce(t *testing.T) {
	echo := sfContact("003B", "Ada", "Lovelace", "ada@example.com", mustTime(t, ts1))
	echo.NexusExternalID = "c1"
	src := &fakeSFSource{contacts: []salesforce.RawContact{echo}}
	crm := newFakeCRM()
	wf, _, store := newMockCRMWorkflow(t, src, crm)
	ctx := context.Background()
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(crm.calls) != 0 {
		t.Fatalf("echo must not be written: %v", crm.calls)
	}
	if got := statuses(t, store); len(got) != 1 || got[0] != runs.StatusSkippedOrigin {
		t.Fatalf("statuses = %v", got)
	}
}

// The other direction must not push a contact that was created from Salesforce back to Salesforce.
func TestSalesforceContacts_SkipsContactsCreatedFromSalesforce(t *testing.T) {
	src := &fakeSource{contacts: []mockcrm.RawContact{contact("new1", "Ada Lovelace", "ada@example.com", ts1)}}
	sink := &fakeSink{}
	wf, _, store := newTestWorkflow(src, sink)
	x := xref.NewMemoryStore()
	wf.XRef = x
	ctx := context.Background()
	_ = x.Link(ctx, xref.Ref{System: "salesforce", ID: "003A"}, xref.Ref{System: "mockcrm", ID: "new1"})

	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sink.pushed) != 0 {
		t.Fatalf("echoed back to salesforce: %+v", sink.pushed)
	}
	if got := statuses(t, store); len(got) != 1 || got[0] != runs.StatusSkippedOrigin {
		t.Fatalf("statuses = %v", got)
	}
}

func TestFanout_SalesforceCreatedContactStillGoesToERPOnly(t *testing.T) {
	src := &fakeSource{contacts: []mockcrm.RawContact{contact("new1", "Ada Lovelace", "ada@example.com", ts1)}}
	sf, erp := &fakeSink{}, &fakeERP{}
	wf, _, store := newFanout(src, sf, erp)
	x := xref.NewMemoryStore()
	wf.XRef = x
	ctx := context.Background()
	_ = x.Link(ctx, xref.Ref{System: "salesforce", ID: "003A"}, xref.Ref{System: "mockcrm", ID: "new1"})

	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sf.pushed) != 0 || len(erp.pushed) != 1 {
		t.Fatalf("sf=%d erp=%d", len(sf.pushed), len(erp.pushed))
	}
	if got := statuses(t, store); len(got) != 1 || got[0] != runs.StatusSynced {
		t.Fatalf("statuses = %v", got)
	}
}

func TestMockCRMContacts_TargetErrorRetriesNextCycle(t *testing.T) {
	src := &fakeSFSource{contacts: []salesforce.RawContact{sfContact("003A", "Ada", "Lovelace", "ada@example.com", mustTime(t, ts1))}}
	crm := &failingCRM{fakeCRM: newFakeCRM(), err: errors.New("crm down")}
	deps, cursors, store := testDeps()
	deps.XRef = xref.NewMemoryStore()
	wf := &MockCRMContactsWorkflow{Deps: deps, Source: src, Sink: crm}
	ctx := context.Background()
	_ = wf.Run(ctx)
	if got := statuses(t, store); got[0] != runs.StatusTargetError {
		t.Fatalf("statuses = %v", got)
	}
	if c, _ := cursors.Get(ctx, MockCRMContactsCursorKey); !c.IsZero() {
		t.Fatalf("cursor advanced: %v", c)
	}
	crm.err = nil
	_ = wf.Run(ctx)
	if len(crm.byID) != 1 {
		t.Fatalf("not retried: %+v", crm.byID)
	}
}

type failingCRM struct {
	*fakeCRM
	err error
}

func (f *failingCRM) CreateContact(ctx context.Context, w mockcrm.ContactWrite) (mockcrm.RawContact, error) {
	if f.err != nil {
		return mockcrm.RawContact{}, f.err
	}
	return f.fakeCRM.CreateContact(ctx, w)
}
