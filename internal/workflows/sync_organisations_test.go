package workflows

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	"nexus/internal/runs"
	"nexus/internal/xref"
)

// ---- fakes ----

type fakeOrgSource struct{ orgs []mockcrm.RawOrganisation }

func (f *fakeOrgSource) PollOrganisations(_ context.Context, since time.Time) ([]mockcrm.RawOrganisation, error) {
	var out []mockcrm.RawOrganisation
	for _, o := range f.orgs {
		if t, _ := time.Parse(time.RFC3339Nano, o.UpdatedAt); t.After(since) {
			out = append(out, o)
		}
	}
	return out, nil
}

func (f *fakeOrgSource) GetOrganisation(_ context.Context, id string) (mockcrm.RawOrganisation, error) {
	for _, o := range f.orgs {
		if o.ID == id {
			return o, nil
		}
	}
	return mockcrm.RawOrganisation{}, &mockcrm.APIError{Status: http.StatusNotFound, Code: "not_found"}
}

type fakeAccountSink struct{ pushed []salesforce.RawAccount }

func (f *fakeAccountSink) UpsertAccount(_ context.Context, a salesforce.RawAccount) error {
	f.pushed = append(f.pushed, a)
	return nil
}

type fakeAccountSource struct{ accounts []salesforce.RawAccount }

func (f *fakeAccountSource) PollAccounts(_ context.Context, since time.Time) ([]salesforce.RawAccount, error) {
	var out []salesforce.RawAccount
	for _, a := range f.accounts {
		if a.SystemModstamp.After(since) {
			out = append(out, a)
		}
	}
	return out, nil
}

func (f *fakeAccountSource) GetAccount(_ context.Context, id string) (salesforce.RawAccount, error) {
	for _, a := range f.accounts {
		if a.ID == id {
			return a, nil
		}
	}
	return salesforce.RawAccount{}, &mockcrm.APIError{Status: 404}
}

// fakeOrgCRM mimics Mock CRM organisations: server-assigned ids, 404 on unknown.
type fakeOrgCRM struct {
	byID  map[string]mockcrm.RawOrganisation
	n     int
	calls []string
}

func newFakeOrgCRM(seed ...mockcrm.RawOrganisation) *fakeOrgCRM {
	f := &fakeOrgCRM{byID: map[string]mockcrm.RawOrganisation{}}
	for _, o := range seed {
		f.byID[o.ID] = o
	}
	return f
}

func (f *fakeOrgCRM) CreateOrganisation(_ context.Context, w mockcrm.OrganisationWrite) (mockcrm.RawOrganisation, error) {
	f.n++
	o := mockcrm.RawOrganisation{ID: "org" + string(rune('0'+f.n)), Name: w.Name, Website: w.Website, Phone: w.Phone, Industry: w.Industry}
	f.byID[o.ID] = o
	f.calls = append(f.calls, "create "+o.ID)
	return o, nil
}

func (f *fakeOrgCRM) UpdateOrganisation(_ context.Context, id string, w mockcrm.OrganisationWrite) (mockcrm.RawOrganisation, error) {
	o, ok := f.byID[id]
	if !ok {
		return mockcrm.RawOrganisation{}, &mockcrm.APIError{Status: http.StatusNotFound}
	}
	o.Name, o.Website, o.Phone, o.Industry = w.Name, w.Website, w.Phone, w.Industry
	f.byID[id] = o
	f.calls = append(f.calls, "update "+id)
	return o, nil
}

func (f *fakeOrgCRM) FindOrganisationByName(_ context.Context, name string) (mockcrm.RawOrganisation, bool, error) {
	for _, o := range f.byID {
		if strings.EqualFold(o.Name, name) {
			return o, true, nil
		}
	}
	return mockcrm.RawOrganisation{}, false, nil
}

func sfAccount(id, name string, at time.Time) salesforce.RawAccount {
	return salesforce.RawAccount{ID: id, Name: name, Website: "https://" + strings.ToLower(name) + ".test", Industry: "Tech", SystemModstamp: at}
}

func rawOrg(id, name, updatedAt string) mockcrm.RawOrganisation {
	return mockcrm.RawOrganisation{ID: id, Name: name, Industry: "Tech", UpdatedAt: updatedAt}
}

// ---- Mock CRM organisations -> Salesforce Accounts ----

func TestSalesforceOrganisations_PushesAccountAndSkipsSalesforceOrigin(t *testing.T) {
	deps, _, store := testDeps()
	x := xref.NewMemoryStore()
	deps.XRef = x
	sink := &fakeAccountSink{}
	wf := &SalesforceOrganisationsWorkflow{Deps: deps, Sink: sink, Source: &fakeOrgSource{orgs: []mockcrm.RawOrganisation{
		rawOrg("o1", "Acme", ts1), rawOrg("o2", "Hogwarts", ts1),
	}}}
	ctx := context.Background()
	// o2 was created from a Salesforce account: must not be pushed back.
	_ = x.Link(ctx, xref.Ref{System: "salesforce", ID: "001HOG"}, xref.Ref{System: "mockcrm", ID: "o2"})

	if wf.ID() != "salesforce/sync_organisations" {
		t.Fatal(wf.ID())
	}
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if len(sink.pushed) != 1 || sink.pushed[0].NexusExternalID != "o1" || sink.pushed[0].Name != "Acme" || sink.pushed[0].Industry != "Tech" {
		t.Fatalf("pushed = %+v", sink.pushed)
	}
	got := statuses(t, store)
	if len(got) != 2 || got[0] != runs.StatusSynced || got[1] != runs.StatusSkippedOrigin {
		t.Fatalf("statuses = %v", got)
	}
}

// ---- Salesforce Accounts -> Mock CRM organisations ----

func newMockCRMOrgWorkflow(src *fakeAccountSource, crm *fakeOrgCRM) (*MockCRMOrganisationsWorkflow, *xref.MemoryStore, *runs.MemoryStore) {
	deps, _, store := testDeps()
	x := xref.NewMemoryStore()
	deps.XRef = x
	return &MockCRMOrganisationsWorkflow{Deps: deps, Source: src, Sink: crm}, x, store
}

func TestMockCRMOrganisations_CreatesLinksUpdatesAndLinksByName(t *testing.T) {
	t0 := mustTime(t, ts1)
	src := &fakeAccountSource{accounts: []salesforce.RawAccount{sfAccount("001A", "Gringotts", t0), sfAccount("001B", "hogwarts", t0)}}
	crm := newFakeOrgCRM(rawOrg("o2", "Hogwarts", ts1))
	wf, x, _ := newMockCRMOrgWorkflow(src, crm)
	ctx := context.Background()

	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if id, ok, _ := x.Target(ctx, xref.Ref{System: "salesforce", ID: "001A"}, "mockcrm"); !ok || crm.byID[id].Name != "Gringotts" {
		t.Fatalf("001A not created/linked: %v %v", id, crm.byID)
	}
	if id, _, _ := x.Target(ctx, xref.Ref{System: "salesforce", ID: "001B"}, "mockcrm"); id != "o2" || len(crm.byID) != 2 {
		t.Fatalf("001B should link to existing o2 by name, got %q (%d orgs)", id, len(crm.byID))
	}

	src.accounts[0].Industry, src.accounts[0].SystemModstamp = "Banking", mustTime(t, ts2)
	if err := wf.Run(ctx); err != nil {
		t.Fatal(err)
	}
	id, _, _ := x.Target(ctx, xref.Ref{System: "salesforce", ID: "001A"}, "mockcrm")
	if crm.byID[id].Industry != "Banking" || len(crm.byID) != 2 {
		t.Fatalf("update should be in place: %+v", crm.byID)
	}
}

func TestMockCRMOrganisations_SkipsAccountsNexusWrote_AndEnsureResolvesThem(t *testing.T) {
	echo := sfAccount("001E", "Acme", mustTime(t, ts1))
	echo.NexusExternalID = "o1"
	src := &fakeAccountSource{accounts: []salesforce.RawAccount{echo}}
	crm := newFakeOrgCRM()
	wf, _, store := newMockCRMOrgWorkflow(src, crm)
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
	// An account Nexus created from CRM org o1 resolves back to o1.
	if id, err := wf.EnsureOrganisation(ctx, "001E"); err != nil || id != "o1" {
		t.Fatalf("ensure = %q %v", id, err)
	}
}

func TestMockCRMOrganisations_EnsureSyncsAccountAndReturnsOrgID(t *testing.T) {
	src := &fakeAccountSource{accounts: []salesforce.RawAccount{sfAccount("001A", "Gringotts", mustTime(t, ts1))}}
	crm := newFakeOrgCRM()
	wf, _, _ := newMockCRMOrgWorkflow(src, crm)
	id, err := wf.EnsureOrganisation(context.Background(), "001A")
	if err != nil || crm.byID[id].Name != "Gringotts" {
		t.Fatalf("ensure = %q %v (%+v)", id, err, crm.byID)
	}
}

// ---- contacts follow their organisation ----

type recordingSF struct {
	contacts []salesforce.RawContact
	order    *[]string
}

func (r *recordingSF) UpsertContact(_ context.Context, c salesforce.RawContact) error {
	*r.order = append(*r.order, "contact "+c.NexusExternalID)
	r.contacts = append(r.contacts, c)
	return nil
}

type recordingAccounts struct {
	order *[]string
	err   error
}

func (r *recordingAccounts) EnsureOrganisation(_ context.Context, id string) error {
	*r.order = append(*r.order, "ensure "+id)
	return r.err
}

func contactInOrg(id, org string) mockcrm.RawContact {
	c := contact(id, "Ada Lovelace", "ada@example.com", ts1)
	c.OrganisationID = org
	return c
}

func TestSalesforceContacts_EnsuresAccountThenLinksByExternalID(t *testing.T) {
	var order []string
	sf := &recordingSF{order: &order}
	wf, _, _ := newTestWorkflow(&fakeSource{contacts: []mockcrm.RawContact{contactInOrg("c1", "o1")}}, &fakeSink{})
	wf.Sink = sf
	wf.Accounts = &recordingAccounts{order: &order}
	wf.XRef = xref.NewMemoryStore()

	if err := wf.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "ensure o1,contact c1" {
		t.Fatalf("order = %v (account must exist before its contact)", order)
	}
	if sf.contacts[0].AccountExternalID != "o1" || sf.contacts[0].AccountID != "" {
		t.Fatalf("contact = %+v", sf.contacts[0])
	}
}

func TestSalesforceContacts_SalesforceOriginOrganisationLinksByAccountID(t *testing.T) {
	var order []string
	sf := &recordingSF{order: &order}
	wf, _, _ := newTestWorkflow(&fakeSource{contacts: []mockcrm.RawContact{contactInOrg("c1", "o2")}}, &fakeSink{})
	wf.Sink = sf
	wf.Accounts = &recordingAccounts{order: &order}
	x := xref.NewMemoryStore()
	wf.XRef = x
	_ = x.Link(context.Background(), xref.Ref{System: "salesforce", ID: "001HOG"}, xref.Ref{System: "mockcrm", ID: "o2"})

	if err := wf.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(order, ",") != "contact c1" { // the Account already exists in Salesforce
		t.Fatalf("order = %v", order)
	}
	if sf.contacts[0].AccountID != "001HOG" || sf.contacts[0].AccountExternalID != "" {
		t.Fatalf("contact = %+v", sf.contacts[0])
	}
}

func TestSalesforceContacts_AccountFailureBlocksContactAndFreezesCursor(t *testing.T) {
	var order []string
	sf := &recordingSF{order: &order}
	wf, cursors, store := newTestWorkflow(&fakeSource{contacts: []mockcrm.RawContact{contactInOrg("c1", "o1")}}, &fakeSink{})
	wf.Sink = sf
	wf.Accounts = &recordingAccounts{order: &order, err: context.DeadlineExceeded}
	wf.XRef = xref.NewMemoryStore()

	_ = wf.Run(context.Background())
	if len(sf.contacts) != 0 || statuses(t, store)[0] != runs.StatusTargetError {
		t.Fatalf("contact must not be pushed ahead of its account: %v %v", sf.contacts, statuses(t, store))
	}
	if c, _ := cursors.Get(context.Background(), SalesforceContactsCursorKey); !c.IsZero() {
		t.Fatalf("cursor advanced: %v", c)
	}
}

type fakeOrgEnsurer struct {
	ids   map[string]string
	calls []string
}

func (f *fakeOrgEnsurer) EnsureOrganisation(_ context.Context, accountID string) (string, error) {
	f.calls = append(f.calls, accountID)
	return f.ids[accountID], nil
}

func TestMockCRMContacts_LinksContactToItsOrganisation(t *testing.T) {
	c := sfContact("003A", "Minerva", "McGonagall", "minerva@hogwarts.test", mustTime(t, ts1))
	c.AccountID, c.AccountName = "001HOG", "Hogwarts"
	src := &fakeSFSource{contacts: []salesforce.RawContact{c, sfContact("003B", "No", "Account", "n@x.test", mustTime(t, ts1))}}
	crm := newFakeCRM()
	wf, _, _ := newMockCRMWorkflow(t, src, crm)
	orgs := &fakeOrgEnsurer{ids: map[string]string{"001HOG": "o2"}}
	wf.Orgs = orgs

	if err := wf.Run(context.Background()); err != nil {
		t.Fatal(err)
	}
	if strings.Join(orgs.calls, ",") != "001HOG" {
		t.Fatalf("ensure calls = %v (only contacts with an account)", orgs.calls)
	}
	if got := crm.byID["new1"]; got.OrganisationID != "o2" || got.Company != "Hogwarts" {
		t.Fatalf("contact = %+v", got)
	}
	if got := crm.byID["new2"]; got.OrganisationID != "" {
		t.Fatalf("accountless contact must not get an organisation: %+v", got)
	}
}
