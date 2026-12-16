package web

import (
	"context"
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

type fakeHealth struct{ err error }

func (f fakeHealth) Health(context.Context) error { return f.err }

func newTestServer(t *testing.T) (*httptest.Server, runs.Store) {
	t.Helper()

	runsStore := runs.NewMemoryStore()
	cursors := platform.NewMemoryCursorStore()

	wf := &workflows.SyncContactsWorkflow{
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

	srv := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), []workflows.Workflow{wf}, cursors, runsStore, noopResetter{},
		fakeHealth{}, "http://mockcrm.example.com", "offline fixture")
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

	resp, err := client.Post(ts.URL+"/workflows/sync-contacts/poll", "application/x-www-form-urlencoded", nil)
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

	form := url.Values{"workflow": {"sync-contacts"}, "source_json": {sampleMockCRMContactJSON}}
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

	form := url.Values{"workflow": {"sync-contacts"}, "source_json": {"{not json"}}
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
