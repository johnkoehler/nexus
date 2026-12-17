package web

import (
	"html/template"
	"net/url"
	"time"

	"nexus/internal/runs"
	"nexus/internal/workflows"
)

var templateFuncs = template.FuncMap{
	// pathEscape makes a workflow ID ("salesforce/sync_contacts") one URL path
	// segment, so it routes to /workflows/{id}.
	"pathEscape": url.PathEscape,
	"formatTime": formatTime,
	"statusClass": func(s runs.Status) string {
		switch s {
		case runs.StatusSynced:
			return "badge badge-ok"
		case runs.StatusSkippedIdempotent, runs.StatusSkippedOrigin:
			return "badge badge-skip"
		case runs.StatusValidationFailed, runs.StatusTargetError:
			return "badge badge-error"
		default:
			return "badge"
		}
	},
}

// formatTime renders a time.Time for display, or an em dash for the zero
// value (no cursor set yet / replay with no cursor).
func formatTime(t time.Time) string {
	if t.IsZero() {
		return "—"
	}
	return t.UTC().Format(time.RFC3339)
}

type workflowView struct {
	ID       string
	Schema   string
	Cursor   time.Time
	AutoPoll bool
}

// workflowsPageView is the Workflows screen: a list of workflows to pick
// from, and the selected one shown either as a diagram or as details.
type workflowsPageView struct {
	Items    []workflowItem
	Selected *workflowSelected // nil when nothing is registered, or NotFound
	View     string            // "diagram" or "details"
	NotFound bool
}

// workflowItem is one row of the left-hand list.
type workflowItem struct {
	ID, Source, Target string
	Composed           bool
	Active             bool
}

type workflowSelected struct {
	ID, Schema, CursorKey string
	Def                   workflows.Definition
	Composed              bool
	Canvas                canvasView

	// Details view only.
	Cursor   time.Time
	AutoPoll bool
	Runs     []runs.Record
}

type checkView struct {
	Name, Role, Target string
	Checked, OK        bool
	Error              string
	At                 time.Time
	Latency            time.Duration
}

type dashboardView struct {
	Checks       []checkView
	Workflows    []workflowView
	RecentRuns   []runs.Record
	SyncedCount  int
	SkippedCount int
	ErrorCount   int
	PollError    string
}

type runsListView struct {
	Runs []runs.Record
}

type runDetailView struct {
	Record   runs.Record
	NotFound bool
	View     string // "payloads" (default) or "mapping"
	FieldMap fieldMapView
}

type mappingView struct {
	Workflows  []workflowView
	Selected   string
	SourceJSON string
	Result     *mappingResult
	Error      string
}

type mappingResult struct {
	CanonicalJSON  string
	TargetJSON     string
	IdempotencyKey string
}

// sampleFor returns an example raw Mock CRM record for a workflow's mapping preview.
func sampleFor(workflowID string) string {
	switch workflowID {
	case workflows.SalesforceOrganisationsWorkflowID:
		return sampleMockCRMOrganisationJSON
	case workflows.MockCRMOrganisationsWorkflowID:
		return sampleSalesforceAccountJSON
	case workflows.MockCRMContactsWorkflowID:
		return sampleSalesforceContactJSON
	case workflows.LeadsWorkflowID:
		return sampleMockCRMLeadJSON
	case workflows.DealsWorkflowID:
		return sampleMockCRMDealJSON
	default:
		return sampleMockCRMContactJSON
	}
}

const sampleMockCRMOrganisationJSON = `{
  "id": "o1",
  "name": "Acme Corp",
  "website": "https://acme.example.com",
  "industry": "Manufacturing",
  "updatedAt": "2026-12-14T08:00:00.000Z"
}`

const sampleSalesforceAccountJSON = `{
  "Id": "001Account01",
  "Name": "Acme Corp",
  "Website": "https://acme.example.com",
  "Phone": "555-0100",
  "Industry": "Manufacturing",
  "SystemModstamp": "2026-12-14T08:00:00.000+0000"
}`

const sampleSalesforceContactJSON = `{
  "Id": "003Salesforce01",
  "FirstName": "Ada",
  "LastName": "Lovelace",
  "Email": "ada@example.com",
  "Phone": "555-0100",
  "AccountId": "001Account01",
  "AccountName": "Acme Corp",
  "SystemModstamp": "2026-12-14T08:00:00Z"
}`

const sampleMockCRMContactJSON = `{
  "id": "c1",
  "name": "Priya Raman",
  "email": "priya@acme.com",
  "phone": "555-0101",
  "company": "Acme Corp",
  "notes": ["2026-12-08T10:00:00.000Z|Prefers email over calls."],
  "lastContactedAt": "2026-12-10T09:00:00.000Z",
  "updatedAt": "2026-12-14T08:00:00.000Z"
}`

const sampleMockCRMLeadJSON = `{
  "id": "l1",
  "name": "Dana Whitfield",
  "company": "Northwind Labs",
  "email": "dana@northwindlabs.io",
  "source": "Web",
  "status": "New",
  "createdAt": "2026-12-13T09:00:00.000Z",
  "updatedAt": "2026-12-14T08:00:00.000Z"
}`

const sampleMockCRMDealJSON = `{
  "id": "d1",
  "title": "Acme annual license",
  "value": 48000,
  "stage": "Negotiation",
  "contactId": "c1",
  "owner": "Alice Chen",
  "expectedCloseDate": "2026-12-24",
  "updatedAt": "2026-12-14T08:00:00.000Z"
}`
