package web

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"nexus/internal/composer"
	"nexus/internal/composer/blocks"
	"nexus/internal/idempotency"
	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/workflows"
)

func newComposerServer(t *testing.T) (*httptest.Server, *workflows.ComposedSet) {
	t.Helper()
	db, err := platform.OpenDB(filepath.Join(t.TempDir(), "nexus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	reg := composer.NewRegistry()
	if err := blocks.Register(reg, blocks.Clients{MockCRMRead: &fakeSource{}, SalesforceWrite: &fakeSink{}}); err != nil {
		t.Fatal(err)
	}
	deps := workflows.Deps{
		Cursors: platform.NewMemoryCursorStore(), Ledger: idempotency.NewMemoryLedger(),
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)), Runs: runs.NewMemoryStore(),
	}
	set := workflows.NewComposedSet(deps, composer.NewSQLiteStore(db, platform.RealClock{}), reg, []string{"salesforce/sync_contacts"}, nil)

	srv := NewServer(slog.New(slog.NewTextHandler(io.Discard, nil)), nil, deps.Cursors, platform.NewMemoryAutoPollStore(false), deps.Runs, noopResetter{}, nil).WithComposer(set)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts, set
}

func do(t *testing.T, method, url, contentType, body string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

const validFlowJSON = `{"id":"composed/sync_contacts","name":"t","nodes":[
 {"id":"a","block":"mockcrm.contacts.source","x":10,"y":10},
 {"id":"b","block":"mockcrm.contact.to_canonical"},
 {"id":"c","block":"salesforce.contact.from_canonical"},
 {"id":"d","block":"salesforce.contact.target"}],
 "edges":[{"from":"a","to":"b"},{"from":"b","to":"c"},{"from":"c","to":"d"}]}`

func TestComposer_EditorLifecycle(t *testing.T) {
	ts, set := newComposerServer(t)
	const js = "application/json"

	// The editor page loads with the palette data.
	if code, body := do(t, "GET", ts.URL+"/composer", "", ""); code != 200 || !strings.Contains(body, "mockcrm.contacts.source") {
		t.Fatalf("GET /composer = %d", code)
	}

	// Validation reports every problem, and a broken flow can still be saved as a draft.
	code, body := do(t, "POST", ts.URL+"/composer/api/validate", js, `{"id":"composed/x","nodes":[{"id":"a","block":"mockcrm.contacts.source"}],"edges":[]}`)
	if code != 200 || !strings.Contains(body, "exactly one target") {
		t.Fatalf("validate = %d %s", code, body)
	}
	code, body = do(t, "PUT", ts.URL+"/composer/api/flows", js, `{"id":"composed/x","nodes":[{"id":"a","block":"mockcrm.contacts.source"}],"edges":[]}`)
	if code != 200 || !strings.Contains(body, `"live":false`) || set.IsLive("composed/x") {
		t.Fatalf("save draft = %d %s", code, body)
	}

	// A valid flow goes live immediately and shows up as a workflow.
	code, body = do(t, "PUT", ts.URL+"/composer/api/flows", js, validFlowJSON)
	if code != 200 || !strings.Contains(body, `"live":true`) || !set.IsLive("composed/sync_contacts") {
		t.Fatalf("save valid = %d %s", code, body)
	}
	if code, body := do(t, "GET", ts.URL+"/workflows", "", ""); code != 200 || !strings.Contains(body, "composed/sync_contacts") {
		t.Fatalf("live flow missing from /workflows (%d)", code)
	}
	if code, body := do(t, "GET", ts.URL+"/workflows/composed%2Fsync_contacts", "", ""); code != 200 || !strings.Contains(body, "canvas-mapper") {
		t.Fatalf("live flow missing from the diagram (%d)", code)
	}
	if code, body := do(t, "GET", ts.URL+"/composer/composed%2Fsync_contacts", "", ""); code != 200 || !strings.Contains(body, "Poll Now") {
		t.Fatalf("editor for a live flow should offer Poll Now (%d)", code)
	}

	// Preview runs without writing.
	code, body = do(t, "POST", ts.URL+"/composer/api/preview", js,
		`{"flow":`+validFlowJSON+`,"payload":"{\"id\":\"c1\",\"name\":\"Ada Lovelace\",\"email\":\"a@example.com\",\"notes\":[],\"updatedAt\":\"2026-12-14T08:00:00.000Z\"}"}`)
	if code != 200 || !strings.Contains(body, "Lovelace") || !strings.Contains(body, `"key"`) {
		t.Fatalf("preview = %d %s", code, body)
	}

	// Built-in ids are refused.
	_, body = do(t, "PUT", ts.URL+"/composer/api/flows", js, strings.Replace(validFlowJSON, "composed/sync_contacts", "salesforce/sync_contacts", 1))
	if !strings.Contains(body, "built-in") {
		t.Errorf("clashing id not refused: %s", body)
	}

	// Delete removes it everywhere.
	if code, _ := do(t, "DELETE", ts.URL+"/composer/api/flows/composed%2Fsync_contacts", "", ""); code != 200 || set.IsLive("composed/sync_contacts") {
		t.Fatalf("delete = %d, live=%v", code, set.IsLive("composed/sync_contacts"))
	}
	if code, _ := do(t, "GET", ts.URL+"/composer/composed%2Fsync_contacts", "", ""); code != 404 {
		t.Errorf("deleted flow page = %d, want 404", code)
	}
}

func TestComposer_APIRejectsNonJSONAndBadBodies(t *testing.T) {
	ts, _ := newComposerServer(t)
	if code, _ := do(t, "PUT", ts.URL+"/composer/api/flows", "application/x-www-form-urlencoded", "id=x"); code != http.StatusUnsupportedMediaType {
		t.Errorf("form post = %d, want 415", code)
	}
	if code, _ := do(t, "PUT", ts.URL+"/composer/api/flows", "application/json", "{not json"); code != http.StatusBadRequest {
		t.Errorf("bad json = %d, want 400", code)
	}
	if code, _ := do(t, "PUT", ts.URL+"/composer/api/flows", "application/json", `{"id":"a/b","bogus":1}`); code == http.StatusOK {
		// unknown fields are tolerated on the wire; the stored document is re-marshalled from the typed flow
		t.Log("unknown fields ignored, as expected")
	}
}
