package crm

import (
	"nexus/internal/connectors/salesforce"
	"nexus/internal/schemas/crm"
)

var salesforceStage = map[string]string{
	crm.StageProspecting: "Prospecting",
	crm.StageQualifying:  "Qualification",
	crm.StageProposal:    "Proposal/Price Quote",
	crm.StageNegotiation: "Negotiation/Review",
	crm.StageWon:         "Closed Won",
	crm.StageLost:        "Closed Lost",
}

// ToSalesforceOpportunity maps a canonical Deal into a Salesforce
// Opportunity. The deal's owner has no Salesforce User to resolve to here,
// so it is dropped.
func ToSalesforceOpportunity(d crm.Deal) salesforce.RawOpportunity {
	closeDate := ""
	if !d.ExpectedCloseDate.IsZero() {
		closeDate = d.ExpectedCloseDate.Format("2006-01-02")
	}
	return salesforce.RawOpportunity{
		Name:                   d.Title,
		Amount:                 d.Value,
		StageName:              salesforceStage[d.Stage],
		CloseDate:              closeDate,
		NexusContactExternalID: d.ContactExternalID,
		NexusExternalID:        d.ExternalID,
	}
}
