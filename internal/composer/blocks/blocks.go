package blocks

import (
	"nexus/internal/composer"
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

// Register adds every block the binary offers, bound to its clients.
func Register(reg *composer.Registry, crm ContactPoller, sf ContactUpserter, erp CustomerUpserter) error {
	for _, b := range []composer.Block{
		MockCRMContactsSource{Client: crm},
		MockCRMContactToCanonical{},
		SalesforceContactFromCanonical{},
		SalesforceContactTarget{Client: sf},
		SAPlingCustomerFromCanonical{},
		SAPlingCustomerTarget{Client: erp},
	} {
		if err := reg.Register(b); err != nil {
			return err
		}
	}
	return nil
}
