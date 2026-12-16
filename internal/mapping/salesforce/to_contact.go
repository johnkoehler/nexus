package salesforce

import (
	"fmt"

	connector "nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

// ToContact maps a raw Salesforce Contact into the canonical schema.
// The Salesforce account link is not carried: the canonical contact has no
// account concept (Mock CRM only has a plain company string).
func ToContact(raw connector.RawContact) (schemas.Contact, error) {
	c := schemas.Contact{
		Schema:          schemas.ContactSchemaV1,
		SourceSystem:    "salesforce",
		ExternalID:      raw.ID,
		FirstName:       raw.FirstName,
		LastName:        raw.LastName,
		Email:           raw.Email,
		Phone:           raw.Phone,
		SourceUpdatedAt: raw.SystemModstamp,
	}
	if err := c.Validate(); err != nil {
		return schemas.Contact{}, fmt.Errorf("map salesforce contact %s: %w", raw.ID, err)
	}
	return c, nil
}
