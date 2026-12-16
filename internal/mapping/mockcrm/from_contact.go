package mockcrm

import (
	connector "nexus/internal/connectors/mockcrm"
	"nexus/internal/schemas"
)

// FromContact maps a canonical Contact into the fields Nexus writes to Mock CRM.
// Mock CRM has a single name string, so first and last are joined. Notes and
// lastContactedAt are Mock CRM's own data and are never sent. Company is sent
// only when the source has one (an empty value never blanks the CRM's).
func FromContact(c schemas.Contact) connector.ContactWrite {
	// Company is sent only when the contact has one; its organisation link is
	// added by the workflow, which alone knows the Mock CRM organisation id.
	return connector.ContactWrite{Name: c.FullName(), Email: c.Email, Phone: c.Phone, Company: c.Company}
}
