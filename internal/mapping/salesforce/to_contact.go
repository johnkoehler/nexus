package salesforce

import (
	"fmt"

	connector "nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

// ToContact maps a raw Salesforce Contact into the canonical schema.
// The contact's Account becomes its organisation (by Salesforce Id) and the
// Account's name its company.
func ToContact(raw connector.RawContact) (schemas.Contact, error) {
	c := schemas.Contact{
		Schema:                 schemas.ContactSchemaV1,
		SourceSystem:           connector.SourceSystem,
		ExternalID:             raw.ID,
		FirstName:              raw.FirstName,
		LastName:               raw.LastName,
		Email:                  raw.Email,
		Phone:                  raw.Phone,
		Company:                raw.AccountName,
		OrganisationExternalID: raw.AccountID,
		SourceUpdatedAt:        raw.SystemModstamp,
	}
	if err := c.Validate(); err != nil {
		return schemas.Contact{}, fmt.Errorf("map salesforce contact %s: %w", raw.ID, err)
	}
	return c, nil
}
