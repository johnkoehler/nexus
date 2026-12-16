package mapping

import (
	"nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

// ToSalesforce maps a canonical Contact into Salesforce's raw shape. The
// source system's ID goes into Nexus_External_Id__c, the upsert key;
// Salesforce assigns its own Id. Company and notes have no home on the
// Salesforce Contact object here, so they are intentionally dropped.
func ToSalesforce(c schemas.Contact) salesforce.RawContact {
	return salesforce.RawContact{
		FirstName:       c.FirstName,
		LastName:        c.LastName,
		Email:           c.Email,
		Phone:           c.Phone,
		SystemModstamp:  c.SourceUpdatedAt,
		NexusExternalID: c.ExternalID,
	}
}
