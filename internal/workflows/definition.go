package workflows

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

func (w *SyncContactsWorkflow) Describe() Definition {
	return Definition{
		Description: "One-way sync of Contacts from Mock CRM into Salesforce.",
		Source:      Endpoint{"Mock CRM", "GET /api/contacts?updated_since=<cursor>"},
		Target:      Endpoint{"Salesforce", "Upsert Contact"},
		Steps: commonSteps(
			"Fetch contacts changed since the cursor, paginated; transient errors are retried with backoff.",
			"Mock CRM contact -> crm.contact.v1 (pipe-delimited notes split into structured entries) -> Salesforce Contact.",
			"",
		),
		Notes: []string{"Also exposes EnsureContact, used by sync-deals to guarantee a contact exists before its deal is pushed."},
	}
}

func (w *SyncLeadsWorkflow) Describe() Definition {
	return Definition{
		Description: "One-way sync of Leads from Mock CRM into Salesforce.",
		Source:      Endpoint{"Mock CRM", "GET /api/leads?updated_since=<cursor>"},
		Target:      Endpoint{"Salesforce", "Upsert Lead"},
		Steps: commonSteps(
			"Fetch leads changed since the cursor, paginated; transient errors are retried with backoff.",
			"Mock CRM lead -> crm.lead.v1 -> Salesforce Lead.",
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
			"Mock CRM deal -> crm.deal.v1 -> Salesforce Opportunity.",
			"Ensure the linked contact exists in Salesforce (fetch and sync it if the ledger hasn't seen it), so out-of-order updates never reference a missing contact.",
		),
		DependsOn: []string{ContactsWorkflowID},
	}
}
