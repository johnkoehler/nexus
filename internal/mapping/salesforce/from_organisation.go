package salesforce

import (
	connector "nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

// FromOrganisation maps a canonical Organisation into a Salesforce Account.
// The source system's ID goes into Nexus_External_Id__c, the upsert key.
func FromOrganisation(o schemas.Organisation) connector.RawAccount {
	return connector.RawAccount{
		Name:            o.Name,
		Website:         o.Website,
		Phone:           o.Phone,
		Industry:        o.Industry,
		SystemModstamp:  o.SourceUpdatedAt,
		NexusExternalID: o.ExternalID,
	}
}
