// Package crm contains domain-scoped canonical schemas for CRM entities
// (crm.contact.v1, ...). Each schema carries only the fields needed for
// sync/orchestration — system-specific quirks stay in the connector and
// mapping layers.
package crm

import (
	"fmt"
	"time"
)

const ContactSchemaV1 = "crm.contact.v1"

// Note is one timestamped free-text note on a contact.
type Note struct {
	At   time.Time
	Text string
}

// Contact is the canonical representation of a CRM contact, independent of
// which source or destination system it came from or is going to.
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

	Notes           []Note
	LastContactedAt time.Time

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
