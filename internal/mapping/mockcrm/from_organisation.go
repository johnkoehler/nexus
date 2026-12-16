package mockcrm

import (
	connector "nexus/internal/connectors/mockcrm"
	"nexus/internal/schemas"
)

// FromOrganisation maps a canonical Organisation into what Nexus writes to
// Mock CRM.
func FromOrganisation(o schemas.Organisation) connector.OrganisationWrite {
	return connector.OrganisationWrite{Name: o.Name, Website: o.Website, Phone: o.Phone, Industry: o.Industry}
}
