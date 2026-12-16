package mockcrm

import (
	"fmt"
	"strings"
	"time"

	connector "nexus/internal/connectors/mockcrm"
	"nexus/internal/schemas"
)

// ToOrganisation maps a raw Mock CRM organisation into the canonical schema.
func ToOrganisation(raw connector.RawOrganisation) (schemas.Organisation, error) {
	updatedAt, err := parseTime("updatedAt", raw.UpdatedAt)
	if err != nil {
		return schemas.Organisation{}, fmt.Errorf("map mockcrm organisation %s: %w", raw.ID, err)
	}
	o := schemas.Organisation{
		Schema:          schemas.OrganisationSchemaV1,
		SourceSystem:    connector.SourceSystem,
		ExternalID:      raw.ID,
		Name:            strings.TrimSpace(raw.Name),
		Website:         raw.Website,
		Phone:           raw.Phone,
		Industry:        raw.Industry,
		SourceUpdatedAt: updatedAt,
	}
	if err := o.Validate(); err != nil {
		return schemas.Organisation{}, fmt.Errorf("map mockcrm organisation %s: %w", raw.ID, err)
	}
	return o, nil
}

// OrganisationUpdatedAt returns raw's updatedAt, or zero if missing or
// malformed (used to step a cursor past an unmappable record).
func OrganisationUpdatedAt(raw connector.RawOrganisation) time.Time {
	return lenientTime(raw.UpdatedAt)
}
