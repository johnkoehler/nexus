package crm

import (
	"nexus/internal/connectors/salesforce"
	"nexus/internal/schemas/crm"
)

var salesforceLeadStatus = map[string]string{
	crm.LeadNew:          "Open - Not Contacted",
	crm.LeadContacted:    "Working - Contacted",
	crm.LeadQualified:    "Qualified", // not in Salesforce's default picklist; add it to the sandbox
	crm.LeadDisqualified: "Closed - Not Converted",
}

// ToSalesforceLead maps a canonical Lead into Salesforce's Lead shape.
// Salesforce requires Company on a Lead; Mock CRM leads may lack one, so
// fall back to a placeholder rather than failing the write.
func ToSalesforceLead(l crm.Lead) salesforce.RawLead {
	company := l.Company
	if company == "" {
		company = "[not provided]"
	}
	return salesforce.RawLead{
		FirstName:       l.FirstName,
		LastName:        l.LastName,
		Email:           l.Email,
		Company:         company,
		LeadSource:      l.LeadSource,
		Status:          salesforceLeadStatus[l.Status],
		NexusExternalID: l.ExternalID,
	}
}
