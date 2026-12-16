package mockcrm

import (
	"fmt"
	"strings"
	"time"

	connector "nexus/internal/connectors/mockcrm"
	"nexus/internal/schemas"
)

// ToContact maps a raw Mock CRM Contact into the canonical schema.
// Mock CRM quirks handled here: a single `name` string. Its notes
// and lastContactedAt are CRM-only and are not part of contact.v1.
func ToContact(raw connector.RawContact) (schemas.Contact, error) {
	first, last := splitName(raw.Name)

	updatedAt, err := parseTime("updatedAt", raw.UpdatedAt)
	if err != nil {
		return schemas.Contact{}, fmt.Errorf("map mockcrm contact %s: %w", raw.ID, err)
	}
	c := schemas.Contact{
		Schema:                 schemas.ContactSchemaV1,
		SourceSystem:           connector.SourceSystem,
		ExternalID:             raw.ID,
		FirstName:              first,
		LastName:               last,
		Email:                  strings.TrimSpace(raw.Email),
		Phone:                  raw.Phone,
		Company:                raw.Company,
		OrganisationExternalID: raw.OrganisationID,
		SourceUpdatedAt:        updatedAt,
	}
	if err := c.Validate(); err != nil {
		return schemas.Contact{}, fmt.Errorf("map mockcrm contact %s: %w", raw.ID, err)
	}
	return c, nil
}

// splitName splits "Priya Raman" into first/last at the final space.
// A single token becomes the last name, since Salesforce requires one.
func splitName(name string) (first, last string) {
	name = strings.TrimSpace(name)
	i := strings.LastIndex(name, " ")
	if i < 0 {
		return "", name
	}
	return strings.TrimSpace(name[:i]), name[i+1:]
}

// parseTime parses an optional RFC3339 timestamp; "" is the zero time.
func parseTime(field, s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("%s %q: %w", field, s, err)
	}
	return t.UTC(), nil
}

// ContactUpdatedAt returns raw's updatedAt, or the zero time if it is
// missing or malformed. Workflows use it to step the cursor past a record
// that failed mapping, without parsing vendor timestamps themselves.
func ContactUpdatedAt(raw connector.RawContact) time.Time { return lenientTime(raw.UpdatedAt) }

func lenientTime(s string) time.Time {
	t, err := parseTime("updatedAt", s)
	if err != nil {
		return time.Time{}
	}
	return t
}
