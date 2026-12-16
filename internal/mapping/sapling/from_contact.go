package sapling

import (
	connector "nexus/internal/connectors/sapling"
	"nexus/internal/schemas"
)

// FromContact maps a canonical Contact into an ERP Customer. The ERP models
// customers as accounts, not people, so the name is the contact's company
// when it has one and the person's name otherwise. The ERP has no field for
// phone, so it is dropped; credit limit, payment terms and the
// blocked flag are ERP-owned master data and are deliberately never sent.
//
// ExternalRef is "<source system>:<source id>", the ERP's de-duplication key
// (the ERP has no native upsert), namespaced so two sources can't collide.
func FromContact(c schemas.Contact) connector.RawCustomer {
	name := c.Company
	if name == "" {
		name = c.FullName()
	}
	return connector.RawCustomer{
		Name:        name,
		Email:       c.Email,
		ExternalRef: c.SourceSystem + ":" + c.ExternalID,
	}
}
