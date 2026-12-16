package salesforce

import (
	"fmt"
	"strings"

	connector "nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

// ToOrganisation maps a raw Salesforce Account into the canonical schema.
func ToOrganisation(raw connector.RawAccount) (schemas.Organisation, error) {
	o := schemas.Organisation{
		Schema:          schemas.OrganisationSchemaV1,
		SourceSystem:    connector.SourceSystem,
		ExternalID:      raw.ID,
		Name:            strings.TrimSpace(raw.Name),
		Website:         raw.Website,
		Phone:           raw.Phone,
		Industry:        raw.Industry,
		SourceUpdatedAt: raw.SystemModstamp,
	}
	if err := o.Validate(); err != nil {
		return schemas.Organisation{}, fmt.Errorf("map salesforce account %s: %w", raw.ID, err)
	}
	return o, nil
}
