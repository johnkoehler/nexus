package web

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	"nexus/internal/idempotency"
	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/workflows"
)

type fakeSource struct{ contacts []mockcrm.RawContact }

func (f *fakeSource) GetContact(context.Context, string) (mockcrm.RawContact, error) {
	return f.contacts[0], nil
}

func (f *fakeSource) PollContacts(context.Context, time.Time) ([]mockcrm.RawContact, error) {
	return f.contacts, nil
}

type fakeSink struct{}

func (f *fakeSink) UpsertContact(context.Context, salesforce.RawContact) error { return nil }

func newTestServer(t *testing.T) (*httptest.Server, runs.Store) {
	t.Helper()

	runsStore := runs.NewMemoryStore()
	cursors := platform.NewMemoryCursorStore()

	wf := &workflows.SalesforceContactsWorkflow{
		Deps: workflows.Deps{
			Cursors: cursors,
			Ledger:  idempotency.NewMemoryLedger(),
			Logger:  slog.New(slog.NewTextHandler(io.Discard, nil)),
			Runs:    runsStore,
		},
		Source: &fakeSource{contacts: []mockcrm.RawContact{
			{ID: "c1", Name: "Ada Lovelace", Email: "ada@example.com", Notes: []string{}, UpdatedAt: "2026-12-14T08:00:00.000Z"},
		}},
		Sink: &fakeSink{},
	}

	srv := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), []workflows.Workflow{wf}, cursors, platform.NewMemoryAutoPollStore(false), runsStore, noopResetter{},
		[]Check{{Name: "Mock CRM", Role: "source", Target: "http://mockcrm.example.com", Ping: func(context.Context) error { return nil }}})
	return httptest.NewServer(srv.Handler()), runsStore
}

func TestServer_Dashboard(t *testing.T) {
	ts, _ := newTestServer(t)
	defer ts.Close()

	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatalf("GET /: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET / status = %d, want 200", resp.StatusCode)
	}
}

func TestServer_PollThenRunsShowUpInHistory(t *testing.T) {
	ts, runsStore := newTestServer(t)
	defer ts.Close()

	client := ts.Client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := client.Post(ts.URL+"/workflows/salesforce%2Fsync_contacts/poll", "application/x-www-form-urlencoded", nil)
	if err != nil {
		t.Fatalf("POST poll: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("POST poll status = %d, want 303", resp.StatusCode)
	}

	list, err := runsStore.List(context.Background())
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	if len(list) != 1 {
		t.Fatalf("len(list) = %d, want 1 after poll", len(list))
	}

	runsResp, err := http.Get(ts.URL + "/runs")
	if err != nil {
		t.Fatalf("GET /runs: %v", err)
	}
	defer runsResp.Body.Close()
	body, _ := io.ReadAll(runsResp.Body)
	if !strings.Contains(string(body), "c1") {
		t.Errorf("/runs body missing synced external id, got: %s", body)
	}

	detailResp, err := http.Get(ts.URL + "/runs/" + list[0].ID)
	if err != nil {
		t.Fatalf("GET /runs/%s: %v", list[0].ID, err)
	}
	defer detailResp.Body.Close()
	if detailResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /runs/%s status = %d, want 200", list[0].ID, detailResp.StatusCode)
	}
}

func TestServer_MappingPreview(t *testing.T) {
	ts, _ := newTestServer(t)
	defer ts.Close()

	form := url.Values{"workflow": {"salesforce/sync_contacts"}, "source_json": {sampleMockCRMContactJSON}}
	resp, err := http.PostForm(ts.URL+"/mapping/preview", form)
	if err != nil {
		t.Fatalf("POST /mapping/preview: %v", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "Idempotency key") {
		t.Errorf("mapping preview response missing idempotency key section, got: %s", body)
	}
	if !strings.Contains(string(body), "priya@acme.com") {
		t.Errorf("mapping preview response missing mapped email, got: %s", body)
	}
}

func TestServer_MappingPreview_InvalidJSON(t *testing.T) {
	ts, _ := newTestServer(t)
	defer ts.Close()

	form := url.Values{"workflow": {"salesforce/sync_contacts"}, "source_json": {"{not json"}}
	resp, err := http.PostForm(ts.URL+"/mapping/preview", form)
	if err != nil {
		t.Fatalf("POST /mapping/preview: %v", err)
	}
	defer resp.Body.Close()

	body, _ := io.ReadAll(resp.Body)
	if !strings.Contains(string(body), "invalid JSON") {
		t.Errorf("expected invalid JSON error in response, got: %s", body)
	}
}

type noopResetter struct{}

func (noopResetter) Reset(context.Context) error { return nil }

func TestServer_WorkflowPages(t *testing.T) {
	ts, _ := newTestServer(t)
	defer ts.Close()

	tests := []struct {
		path       string
		wantStatus int
		wantBody   string
	}{
		{"/workflows", http.StatusOK, "salesforce/sync_contacts"},
		{"/workflows/salesforce%2Fsync_contacts", http.StatusOK, "contact.v1"},
		{"/workflows/salesforce%2Fsync_contacts", http.StatusOK, "idempotency check"},
		{"/workflows/nope", http.StatusNotFound, "Workflow not found"},
		// Diagram is the default view; Details is a tab, not a different page.
		{"/workflows/salesforce%2Fsync_contacts", http.StatusOK, `class="canvas"`},
		{"/workflows/salesforce%2Fsync_contacts", http.StatusOK, `aria-current="page"`},
		{"/workflows/salesforce%2Fsync_contacts?view=details", http.StatusOK, "Recent runs"},
		{"/workflows/salesforce%2Fsync_contacts?view=details", http.StatusOK, "Cursor key"},
		{"/workflows", http.StatusOK, "canvas-target"},
		// Old canvas links redirect to the diagram view.
		{"/canvas", http.StatusOK, "canvas-target"},
		{"/canvas/salesforce%2Fsync_contacts", http.StatusOK, "idempotency check"},
		{"/canvas/nope", http.StatusNotFound, "Workflow not found"},
	}
	for _, tt := range tests {
		t.Run(tt.path+"/"+tt.wantBody, func(t *testing.T) {
			resp, err := http.Get(ts.URL + tt.path)
			if err != nil {
				t.Fatalf("GET %s: %v", tt.path, err)
			}
			defer resp.Body.Close()
			body, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != tt.wantStatus {
				t.Fatalf("status = %d, want %d", resp.StatusCode, tt.wantStatus)
			}
			if !strings.Contains(string(body), tt.wantBody) {
				t.Errorf("body missing %q: %s", tt.wantBody, body)
			}
		})
	}
}

func TestServer_ToggleAutoPoll(t *testing.T) {
	ts, _ := newTestServer(t)
	defer ts.Close()

	client := ts.Client()
	client.CheckRedirect = func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }

	resp, err := client.PostForm(ts.URL+"/workflows/salesforce%2Fsync_contacts/auto-poll",
		url.Values{"enabled": {"true"}, "next": {"/workflows/salesforce%2Fsync_contacts"}})
	if err != nil {
		t.Fatalf("POST auto-poll: %v", err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusSeeOther || resp.Header.Get("Location") != "/workflows/salesforce%2Fsync_contacts" {
		t.Fatalf("status=%d location=%q, want 303 to /workflows/salesforce%%2Fsync_contacts", resp.StatusCode, resp.Header.Get("Location"))
	}

	page, err := http.Get(ts.URL + "/workflows/salesforce%2Fsync_contacts?view=details")
	if err != nil {
		t.Fatal(err)
	}
	defer page.Body.Close()
	body, _ := io.ReadAll(page.Body)
	if !strings.Contains(string(body), "<strong>On</strong>") {
		t.Errorf("detail page should show auto-poll On: %s", body)
	}

	// An off-site "next" must not become an open redirect.
	resp, err = client.PostForm(ts.URL+"/workflows/salesforce%2Fsync_contacts/auto-poll",
		url.Values{"enabled": {"false"}, "next": {"//evil.example"}})
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if loc := resp.Header.Get("Location"); loc != "/" {
		t.Errorf("Location = %q, want /", loc)
	}
}

func TestServer_HeaderOnEveryPage(t *testing.T) {
	ts, _ := newTestServer(t)
	defer ts.Close()

	for _, path := range []string{"/", "/workflows", "/workflows/salesforce%2Fsync_contacts", "/runs", "/mapping"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatalf("GET %s: %v", path, err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(string(body), `class="brand-name">Nexus`) {
			t.Errorf("GET %s: missing Nexus header", path)
		}
	}
}

func TestServer_PingShowsPerSystemResults(t *testing.T) {
	checks := []Check{
		{Name: "Good", Role: "source", Target: "http://good", Ping: func(context.Context) error { return nil }},
		{Name: "Bad", Role: "target", Target: "http://bad", Ping: func(context.Context) error { return errors.New("401 token expired") }},
	}
	srv := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), []workflows.Workflow{}, platform.NewMemoryCursorStore(), platform.NewMemoryAutoPollStore(false), runs.NewMemoryStore(), noopResetter{}, checks)
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	body := func() string {
		resp, err := http.Get(ts.URL + "/")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return string(b)
	}
	if !strings.Contains(body(), "not checked") {
		t.Fatal("before pinging, systems should read 'not checked'")
	}
	resp, err := client.Post(ts.URL+"/ping", "application/x-www-form-urlencoded", nil)
	if err != nil || resp.StatusCode != http.StatusSeeOther {
		t.Fatalf("ping: %v %v", resp, err)
	}
	page := body()
	if !strings.Contains(page, "badge-ok\">OK") || !strings.Contains(page, "401 token expired") || strings.Contains(page, "not checked") {
		t.Fatalf("dashboard after ping:\n%s", page)
	}
}

func TestServer_RunDetailTabs(t *testing.T) {
	ts, store := newTestServer(t)
	defer ts.Close()
	rec, err := store.Append(context.Background(), runs.Record{
		WorkflowID: "salesforce/sync_contacts", SourceSystem: "mockcrm", ExternalID: "c1", Status: runs.StatusSynced,
		SourcePayload:    `{"id":"c1","name":"Ada Lovelace","email":"ada@example.com"}`,
		CanonicalPayload: `{"ExternalID":"c1","FirstName":"Ada","LastName":"Lovelace","Email":"ada@example.com"}`,
		TargetPayload:    `{"FirstName":"Ada","LastName":"Lovelace","Email":"ada@example.com"}`,
	})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		query, want string
	}{
		{"", "Source payload"}, // payloads is the default tab
		{"?view=payloads", "Canonical payload"},
		{"?view=mapping", `class="fieldmap"`},
		{"?view=mapping", "name → FirstName"},
		{"?view=mapping", "Source: Mock CRM"},
		{"?view=mapping", "Canonical: contact.v1"},
		{"?view=mapping", "inferred from this run"},
	}
	for _, tt := range tests {
		resp, err := http.Get(ts.URL + "/runs/" + rec.ID + tt.query)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), tt.want) {
			t.Errorf("GET %s: status %d, missing %q", tt.query, resp.StatusCode, tt.want)
		}
	}
	// The mapping tab doesn't also dump the raw payload blocks.
	resp, _ := http.Get(ts.URL + "/runs/" + rec.ID + "?view=mapping")
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if strings.Contains(string(body), "<h3>Source payload</h3>") {
		t.Error("mapping tab should not render the payload view")
	}
}

// Pages that show tables or side-by-side payloads use the full page width
// rather than the 1000px reading column.
func TestServer_DataPagesUseFullWidth(t *testing.T) {
	ts, store := newTestServer(t)
	defer ts.Close()
	rec, _ := store.Append(context.Background(), runs.Record{WorkflowID: "salesforce/sync_contacts", ExternalID: "c1", Status: runs.StatusSynced})
	for _, path := range []string{"/", "/runs", "/runs/" + rec.ID, "/mapping"} {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if !strings.Contains(string(body), `<main class="wide"`) {
			t.Errorf("%s should render a full-width <main>", path)
		}
	}
}
