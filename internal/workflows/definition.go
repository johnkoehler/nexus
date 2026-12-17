package workflows

import "fmt"

// Definition is a static, human-readable description of a workflow for
// inspection in the web UI. It is documentation that lives next to the code
// it describes; it does not drive execution.
type Definition struct {
	Description string
	Source      Endpoint
	Target      Endpoint
	// Steps are the ordered stages of one cycle.
	Steps []Step
	// DependsOn lists workflow IDs that should run earlier in a cycle, or
	// whose records this workflow ensures exist in the target.
	DependsOn []string
	// Notes are known gaps and vendor quirks worth knowing about.
	Notes []string
}

// Endpoint names a system and the operation the workflow performs on it.
type Endpoint struct {
	System    string
	Operation string
}

// Step is one named stage of a workflow cycle.
type Step struct {
	Name   string
	Detail string
}

// commonSteps builds the standard pipeline stages; prepare is the
// workflow-specific pre-push step (empty for none).
func commonSteps(pollOp, mapOp, prepare string) []Step {
	steps := []Step{
		{"poll", pollOp},
		{"map", mapOp},
		{"idempotency check", "Skip (SKIPPED_IDEMPOTENT) if (workflow, source system, source id, payload hash) was already synced."},
	}
	if prepare != "" {
		steps = append(steps, Step{"prepare", prepare})
	}
	return append(steps,
		Step{"push", "Upsert into the target. A failure records TARGET_ERROR and freezes the cursor; the next cycle retries."},
		Step{"record + advance cursor", "Write the ledger entry and run record; persist the new high-water mark only after the batch succeeds."},
	)
}

func (w *SalesforceContactsWorkflow) Describe() Definition {
	return Definition{
		Description: "One-way sync of Contacts from Mock CRM into Salesforce.",
		Source:      Endpoint{"Mock CRM", "GET /api/contacts?updated_since=<cursor>"},
		Target:      Endpoint{"Salesforce", "Upsert Contact"},
		Steps: commonSteps(
			"Fetch contacts changed since the cursor, paginated; transient errors are retried with backoff.",
			"Mock CRM contact -> contact.v1 (first/last split from its single name) -> Salesforce Contact.",
			"",
		),
		DependsOn: []string{SalesforceOrganisationsWorkflowID},
		Notes:     []string{"Skips (SKIPPED_ORIGIN) Mock CRM contacts that mockcrm/sync_contacts created from Salesforce, so they aren't echoed back as duplicates.", "Also exposes EnsureContact, used by salesforce/sync_deals to guarantee a contact exists before its deal is pushed."},
	}
}

func (w *ERPContactsWorkflow) Describe() Definition {
	return Definition{
		Description: "One-way sync of Contacts from Mock CRM into the SAPling as Customers.",
		Source:      Endpoint{"Mock CRM", "GET /api/contacts?updated_since=<cursor>"},
		Target:      Endpoint{"SAPling", "POST /api/customers (de-duplicated on externalRef), PATCH if it already existed"},
		Steps: commonSteps(
			"Fetch contacts changed since the cursor, paginated; transient errors are retried with backoff.",
			"Mock CRM contact -> contact.v1 -> ERP Customer (name = company, else the person's name; externalRef = mockcrm:<id>).",
			"",
		),
		Notes: []string{
			"The ERP owns credit limit, payment terms and blocked: they are never sent, so a sync never overwrites them.",
			"Phone has no home on an ERP customer and is dropped.",
			"Two contacts at the same company become two customers (one per CRM contact); there is no account de-duplication yet.",
		},
	}
}

func (w *FanoutContactsWorkflow) Describe() Definition {
	return Definition{
		Description: "Syncs Contacts from Mock CRM into Salesforce and the SAPling in one pass: one poll, one mapping, two writes.",
		Source:      Endpoint{"Mock CRM", "GET /api/contacts?updated_since=<cursor>"},
		Target:      Endpoint{"Salesforce + SAPling", "Upsert Contact; POST/PATCH Customer"},
		Steps: commonSteps(
			"Fetch contacts changed since the cursor, paginated; transient errors are retried with backoff.",
			"Mock CRM contact -> contact.v1 -> Salesforce Contact and ERP Customer (same mappers as the single-target workflows).",
			"",
		),
		DependsOn: []string{SalesforceOrganisationsWorkflowID},
		Notes: []string{
			"A contact that mockcrm/sync_contacts created from Salesforce is sent to the ERP but not back to Salesforce.",
			"Both targets are always attempted. If either fails the record is TARGET_ERROR and the cursor freezes; the next cycle re-sends to both (safe: both writes are idempotent upserts).",
			"Has its own cursor and ledger, independent of salesforce/sync_contacts and sapling/sync_contacts. Running it alongside them is redundant but harmless.",
		},
	}
}

func (w *SyncLeadsWorkflow) Describe() Definition {
	return Definition{
		Description: "One-way sync of Leads from Mock CRM into Salesforce.",
		Source:      Endpoint{"Mock CRM", "GET /api/leads?updated_since=<cursor>"},
		Target:      Endpoint{"Salesforce", "Upsert Lead"},
		Steps: commonSteps(
			"Fetch leads changed since the cursor, paginated; transient errors are retried with backoff.",
			"Mock CRM lead -> lead.v1 -> Salesforce Lead.",
			"",
		),
		Notes: []string{"Known gap: converting a lead in Mock CRM deletes it, and polling cannot see deletions, so the Salesforce lead is left as-is."},
	}
}

func (w *SyncDealsWorkflow) Describe() Definition {
	return Definition{
		Description: "One-way sync of Deals from Mock CRM into Salesforce Opportunities.",
		Source:      Endpoint{"Mock CRM", "GET /api/deals?updated_since=<cursor>"},
		Target:      Endpoint{"Salesforce", "Upsert Opportunity"},
		Steps: commonSteps(
			"Fetch deals changed since the cursor, paginated; transient errors are retried with backoff.",
			"Mock CRM deal -> deal.v1 -> Salesforce Opportunity.",
			"Ensure the linked contact exists in Salesforce (fetch and sync it if the ledger hasn't seen it), so out-of-order updates never reference a missing contact.",
		),
		DependsOn: []string{SalesforceContactsWorkflowID},
	}
}

// Graph is a workflow drawn as boxes and arrows. It is read-only documentation
// for the canvas view: it never drives execution.
type Graph struct {
	Nodes []GraphNode
	Edges []GraphEdge
}

// GraphNode kinds, used for styling.
const (
	NodeSource = "source"
	NodeMapper = "mapper"
	NodeGuard  = "guard"
	NodeTarget = "target"
)

// GraphNode is one box. ID is unique within the graph.
type GraphNode struct {
	ID     string
	Kind   string
	Title  string
	Detail string
}

// GraphEdge connects two nodes; Label is the port type carried, if known.
type GraphEdge struct {
	From, To, Label string
}

// Grapher is implemented by workflows that know their real structure
// (composed flows). Others get GraphOf's approximation from Describe().
type Grapher interface {
	Graph() Graph
}

// GraphOf returns w's own graph if it has one, else a linear approximation
// built from its Definition: source, the map/idempotency/prepare steps, target.
func GraphOf(w Workflow) Graph {
	if g, ok := w.(Grapher); ok {
		return g.Graph()
	}
	return graphFromDefinition(w.Describe())
}

func graphFromDefinition(d Definition) Graph {
	g := Graph{Nodes: []GraphNode{{ID: "source", Kind: NodeSource, Title: d.Source.System, Detail: d.Source.Operation}}}
	for i, s := range d.Steps {
		kind := ""
		switch s.Name {
		case "map":
			kind = NodeMapper
		case "idempotency check", "prepare":
			kind = NodeGuard
		}
		if kind != "" {
			g.Nodes = append(g.Nodes, GraphNode{ID: fmt.Sprintf("step%d", i), Kind: kind, Title: s.Name, Detail: s.Detail})
		}
	}
	g.Nodes = append(g.Nodes, GraphNode{ID: "target", Kind: NodeTarget, Title: d.Target.System, Detail: d.Target.Operation})
	for i := 1; i < len(g.Nodes); i++ {
		g.Edges = append(g.Edges, GraphEdge{From: g.Nodes[i-1].ID, To: g.Nodes[i].ID})
	}
	return g
}
