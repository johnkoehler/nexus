package mapping

import (
	"nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

var salesforceStage = map[string]string{
	schemas.StageProspecting: "Prospecting",
	schemas.StageQualifying:  "Qualification",
	schemas.StageProposal:    "Proposal/Price Quote",
	schemas.StageNegotiation: "Negotiation/Review",
	schemas.StageWon:         "Closed Won",
	schemas.StageLost:        "Closed Lost",
}

// ToSalesforceOpportunity maps a canonical Deal into a Salesforce
// Opportunity. The deal's owner has no Salesforce User to resolve to here,
// so it is dropped.
func ToSalesforceOpportunity(d schemas.Deal) salesforce.RawOpportunity {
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
