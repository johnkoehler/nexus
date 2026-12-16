package schemas

import (
	"fmt"
	"time"
)

const LeadSchemaV1 = "lead.v1"

// Lead statuses are normalized so every system maps to/from the same set.
const (
	LeadNew          = "new"
	LeadContacted    = "contacted"
	LeadQualified    = "qualified"
	LeadDisqualified = "disqualified"
)

// Lead is the canonical representation of an unqualified prospect.
type Lead struct {
	Schema string

	SourceSystem string
	ExternalID   string

	FirstName string
	LastName  string
	Email     string
	Company   string

	// LeadSource is the channel it came from (e.g. "Web", "Referral"),
	// passed through as free text.
	LeadSource string
	// Status is one of the Lead* constants.
	Status string

	SourceUpdatedAt time.Time
}

func (l Lead) Validate() error {
	switch {
	case l.SourceSystem == "":
		return fmt.Errorf("lead: source system is required")
	case l.ExternalID == "":
		return fmt.Errorf("lead: external id is required")
	case l.LastName == "":
		return fmt.Errorf("lead: name is required")
	case l.Email == "":
		return fmt.Errorf("lead: email is required")
	case l.SourceUpdatedAt.IsZero():
		return fmt.Errorf("lead: source updated at is required")
	}
	switch l.Status {
	case LeadNew, LeadContacted, LeadQualified, LeadDisqualified:
	default:
		return fmt.Errorf("lead: unknown status %q", l.Status)
	}
	return nil
}

// Fingerprint is the copy of l hashed for idempotency (no timestamp).
func (l Lead) Fingerprint() Lead {
	l.SourceUpdatedAt = time.Time{}
	return l
}
