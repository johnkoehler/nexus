package salesforce

import (
	connector "nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

// FromContact maps a canonical Contact into Salesforce's raw shape. The
// source system's ID goes into Nexus_External_Id__c, the upsert key;
// Salesforce assigns its own Id. Company has no home on the
// Salesforce Contact object here, so they are intentionally dropped.
func FromContact(c schemas.Contact) connector.RawContact {
	return connector.RawContact{
		FirstName:       c.FirstName,
		LastName:        c.LastName,
		Email:           c.Email,
		Phone:           c.Phone,
		SystemModstamp:  c.SourceUpdatedAt,
		NexusExternalID: c.ExternalID,
	}
}
