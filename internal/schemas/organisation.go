package schemas

import (
	"fmt"
	"time"
)

const OrganisationSchemaV1 = "organisation.v1"

// Organisation is the canonical representation of a company that people
// belong to: a Salesforce Account, a Mock CRM organisation. Contacts point at
// it via Contact.OrganisationExternalID.
type Organisation struct {
	Schema string

	SourceSystem string
	ExternalID   string

	Name     string
	Website  string
	Phone    string
	Industry string

	SourceUpdatedAt time.Time
}

func (o Organisation) Validate() error {
	switch {
	case o.SourceSystem == "":
		return fmt.Errorf("organisation: source system is required")
	case o.ExternalID == "":
		return fmt.Errorf("organisation: external id is required")
	case o.Name == "":
		return fmt.Errorf("organisation: name is required")
	case o.SourceUpdatedAt.IsZero():
		return fmt.Errorf("organisation: source updated at is required")
	}
	return nil
}

// Fingerprint is the content hashed for idempotency (no modification time).
func (o Organisation) Fingerprint() Organisation {
	o.SourceUpdatedAt = time.Time{}
	return o
}
