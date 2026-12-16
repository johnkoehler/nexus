package mapping

import (
	"nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

var salesforceLeadStatus = map[string]string{
	schemas.LeadNew:          "Open - Not Contacted",
	schemas.LeadContacted:    "Working - Contacted",
	schemas.LeadQualified:    "Qualified", // not in Salesforce's default picklist; add it to the sandbox
	schemas.LeadDisqualified: "Closed - Not Converted",
}

// ToSalesforceLead maps a canonical Lead into Salesforce's Lead shape.
// Salesforce requires Company on a Lead; Mock CRM leads may lack one, so
// fall back to a placeholder rather than failing the write.
func ToSalesforceLead(l schemas.Lead) salesforce.RawLead {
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
