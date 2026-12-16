// Package crm transforms between raw connector payloads and the canonical
// crm schemas. Transformations here are pure and deterministic; API calls
// and state updates stay in connectors and workflows.
package mapping

import (
	"fmt"
	"strings"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/schemas"
)

// FromMockCRMContact maps a raw Mock CRM Contact into the canonical schema.
// Mock CRM quirks handled here: a single `name` string, and notes stored as
// "<timestamp>|<text>" strings.
func FromMockCRMContact(raw mockcrm.RawContact) (schemas.Contact, error) {
	first, last := splitName(raw.Name)

	updatedAt, err := parseTime("updatedAt", raw.UpdatedAt)
	if err != nil {
		return schemas.Contact{}, fmt.Errorf("map mockcrm contact %s: %w", raw.ID, err)
	}
	lastContacted, err := parseTime("lastContactedAt", raw.LastContactedAt)
	if err != nil {
		return schemas.Contact{}, fmt.Errorf("map mockcrm contact %s: %w", raw.ID, err)
	}

	var notes []schemas.Note
	for _, n := range raw.Notes {
		note, err := parseNote(n)
		if err != nil {
			return schemas.Contact{}, fmt.Errorf("map mockcrm contact %s: %w", raw.ID, err)
		}
		notes = append(notes, note)
	}

	c := schemas.Contact{
		Schema:          schemas.ContactSchemaV1,
		SourceSystem:    mockcrm.SourceSystem,
		ExternalID:      raw.ID,
		FirstName:       first,
		LastName:        last,
		Email:           strings.TrimSpace(raw.Email),
		Phone:           raw.Phone,
		Company:         raw.Company,
		Notes:           notes,
		LastContactedAt: lastContacted,
		SourceUpdatedAt: updatedAt,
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

// parseNote splits on the FIRST "|" only: the text itself may contain pipes.
func parseNote(s string) (schemas.Note, error) {
	ts, text, ok := strings.Cut(s, "|")
	if !ok {
		return schemas.Note{}, fmt.Errorf("note %q: missing \"|\" separator", s)
	}
	at, err := time.Parse(time.RFC3339Nano, ts)
	if err != nil {
		return schemas.Note{}, fmt.Errorf("note %q: bad timestamp: %w", s, err)
	}
	return schemas.Note{At: at.UTC(), Text: text}, nil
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

// MockCRMUpdatedAt returns raw's updatedAt, or the zero time if it is
// missing or malformed. Workflows use it to step the cursor past a record
// that failed mapping, without parsing vendor timestamps themselves.
func MockCRMUpdatedAt(raw mockcrm.RawContact) time.Time { return lenientTime(raw.UpdatedAt) }

func lenientTime(s string) time.Time {
	t, err := parseTime("updatedAt", s)
	if err != nil {
		return time.Time{}
	}
	return t
}
