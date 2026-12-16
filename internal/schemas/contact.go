// Package schemas contains the canonical, system-neutral schemas
// (contact.v1, ...). Each schema carries only the fields needed for
// sync/orchestration — system-specific quirks stay in the connector and
// mapping layers.
package schemas

import (
	"fmt"
	"time"
)

const ContactSchemaV1 = "contact.v1"

// Contact is the canonical representation of a person we hold contact details
// for, independent of which source or destination system it came from or is
// going to. It carries only what systems agree on and workflows act on:
// identity, name, email, phone and company. CRM-only data such as notes and
// last-contacted time belongs to a future note.v1 / activity.v1 schema, not here.
type Contact struct {
	Schema string

	// SourceSystem and ExternalID identify where this record came from
	// ("mockcrm", "salesforce") and its ID there.
	SourceSystem string
	ExternalID   string

	FirstName string
	LastName  string
	Email     string
	Phone     string
	Company   string

	// OrganisationExternalID is the contact's organisation's ID in
	// SourceSystem (empty if none). The workflow guarantees that organisation
	// is synced before the contact.
	OrganisationExternalID string

	// SourceUpdatedAt is the source system's last-modified timestamp. It
	// drives cursor advancement but is deliberately excluded from the
	// idempotency content hash (see Fingerprint).
	SourceUpdatedAt time.Time
}

// Validate checks the minimal invariants required to sync a Contact.
func (c Contact) Validate() error {
	if c.SourceSystem == "" {
		return fmt.Errorf("contact: source system is required")
	}
	if c.ExternalID == "" {
		return fmt.Errorf("contact: external id is required")
	}
	if c.LastName == "" {
		return fmt.Errorf("contact: name is required")
	}
	if c.Email == "" {
		return fmt.Errorf("contact: email is required")
	}
	if c.SourceUpdatedAt.IsZero() {
		return fmt.Errorf("contact: source updated at is required")
	}
	return nil
}

// FullName is "First Last", or just the last name when there is no first name.
func (c Contact) FullName() string {
	if c.FirstName == "" {
		return c.LastName
	}
	return c.FirstName + " " + c.LastName
}

// Fingerprint returns the copy of c that is hashed for idempotency: the
// record's content without its modification timestamp, so a touch that
// changes nothing doesn't trigger a duplicate write.
func (c Contact) Fingerprint() Contact {
	c.SourceUpdatedAt = time.Time{}
	return c
}
