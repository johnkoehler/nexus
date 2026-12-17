package blocks

import (
	"nexus/internal/composer"
	"nexus/internal/xref"
)

// SampleContactsFlowID identifies the starter flow.
const SampleContactsFlowID = "composed/sync_contacts"

// SampleContactsFlow is salesforce/sync_contacts expressed as data: Mock CRM
// contacts -> contact.v1 -> Salesforce Contact. It has no prepare or echo
// suppression yet, so it must not run alongside mockcrm/sync_contacts
// unattended (contacts created from Salesforce would be written back).
func SampleContactsFlow() composer.Flow {
	return composer.Flow{
		ID:   SampleContactsFlowID,
		Name: "Mock CRM contacts to Salesforce (sample)",
		Nodes: []composer.Node{
			{ID: "src", Block: "mockcrm.contacts.source"},
			{ID: "to_canonical", Block: "mockcrm.contact.to_canonical"},
			{ID: "from_canonical", Block: "salesforce.contact.from_canonical"},
			{ID: "dst", Block: "salesforce.contact.target"},
		},
		Edges: []composer.Edge{
			{From: "src", To: "to_canonical"},
			{From: "to_canonical", To: "from_canonical"},
			{From: "from_canonical", To: "dst"},
		},
	}
}

// Clients are the connectors and stores the blocks run against. Any field may
// be nil in tests that only validate or preview a flow (nothing is called).
type Clients struct {
	MockCRMRead     ContactPoller
	MockCRMWrite    MockCRMContactWriter
	SalesforceRead  SalesforceContactPoller
	SalesforceWrite ContactUpserter
	SAPling         CustomerUpserter
	XRef            xref.Store
}

// Register adds every block the binary offers, bound to its clients.
func Register(reg *composer.Registry, c Clients) error {
	for _, b := range []composer.Block{
		// Mock CRM -> canonical -> Salesforce / SAPling
		MockCRMContactsSource{Client: c.MockCRMRead},
		MockCRMContactToCanonical{},
		SalesforceContactFromCanonical{},
		SalesforceContactTarget{Client: c.SalesforceWrite},
		SAPlingCustomerFromCanonical{},
		SAPlingCustomerTarget{Client: c.SAPling},
		// Salesforce -> canonical -> Mock CRM
		SalesforceContactsSource{Client: c.SalesforceRead},
		SalesforceContactToCanonical{},
		MockCRMContactFromCanonical{},
		MockCRMContactTarget{Client: c.MockCRMWrite, XRef: c.XRef},
	} {
		if err := reg.Register(b); err != nil {
			return err
		}
	}
	return nil
}
