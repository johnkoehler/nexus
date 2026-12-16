package mockcrm

import (
	"fmt"
	"strings"
	"time"

	connector "nexus/internal/connectors/mockcrm"
	"nexus/internal/schemas"
)

var mockLeadStatus = map[string]string{
	"New":          schemas.LeadNew,
	"Contacted":    schemas.LeadContacted,
	"Qualified":    schemas.LeadQualified,
	"Disqualified": schemas.LeadDisqualified,
}

// ToLead maps a raw Mock CRM Lead into the canonical schema.
func ToLead(raw connector.RawLead) (schemas.Lead, error) {
	status, ok := mockLeadStatus[raw.Status]
	if !ok {
		return schemas.Lead{}, fmt.Errorf("map mockcrm lead %s: unknown status %q", raw.ID, raw.Status)
	}
	updatedAt, err := parseTime("updatedAt", raw.UpdatedAt)
	if err != nil {
		return schemas.Lead{}, fmt.Errorf("map mockcrm lead %s: %w", raw.ID, err)
	}
	first, last := splitName(raw.Name)

	l := schemas.Lead{
		Schema:          schemas.LeadSchemaV1,
		SourceSystem:    connector.SourceSystem,
		ExternalID:      raw.ID,
		FirstName:       first,
		LastName:        last,
		Email:           strings.TrimSpace(raw.Email),
		Company:         raw.Company,
		LeadSource:      raw.Source,
		Status:          status,
		SourceUpdatedAt: updatedAt,
	}
	if err := l.Validate(); err != nil {
		return schemas.Lead{}, fmt.Errorf("map mockcrm lead %s: %w", raw.ID, err)
	}
	return l, nil
}

// LeadUpdatedAt returns raw's updatedAt, or zero if missing/malformed.
func LeadUpdatedAt(raw connector.RawLead) time.Time { return lenientTime(raw.UpdatedAt) }
