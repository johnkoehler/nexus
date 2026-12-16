package salesforce

import (
	connector "nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

// FromContact maps a canonical Contact into Salesforce's raw shape. The
// source system's ID goes into Nexus_External_Id__c, the upsert key;
// Salesforce assigns its own Id. The contact's organisation is linked to the
// Account holding that organisation's ID as its Nexus_External_Id__c (the
// workflow swaps this for a plain AccountId when the Account originated in
// Salesforce). The company string has no home on the Contact object: the
// company is the Account.
func FromContact(c schemas.Contact) connector.RawContact {
	return connector.RawContact{
		FirstName:         c.FirstName,
		LastName:          c.LastName,
		Email:             c.Email,
		Phone:             c.Phone,
		SystemModstamp:    c.SourceUpdatedAt,
		NexusExternalID:   c.ExternalID,
		AccountExternalID: c.OrganisationExternalID,
	}
}
