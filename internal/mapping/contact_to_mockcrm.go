package mapping

import (
	"nexus/internal/connectors/mockcrm"
	"nexus/internal/schemas"
)

// ToMockCRM maps a canonical Contact into the fields Nexus writes to Mock CRM.
// Mock CRM has a single name string, so first and last are joined. Company,
// notes and lastContactedAt are Mock CRM's own data and are never sent: a
// Salesforce contact has no company string, and an update must not blank it.
func ToMockCRM(c schemas.Contact) mockcrm.ContactWrite {
	return mockcrm.ContactWrite{Name: c.FullName(), Email: c.Email, Phone: c.Phone}
}
