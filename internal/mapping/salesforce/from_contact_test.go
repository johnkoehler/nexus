package salesforce

import (
	"encoding/json"
	"os"
	"testing"

	mockcrmapi "nexus/internal/connectors/mockcrm"
	mockcrmmap "nexus/internal/mapping/mockcrm"
)

func loadMockCRMFixture(t *testing.T) map[string]mockcrmapi.RawContact {
	t.Helper()
	b, err := os.ReadFile("../../../testdata/mockcrm_contacts.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var list []mockcrmapi.RawContact
	if err := json.Unmarshal(b, &list); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	m := map[string]mockcrmapi.RawContact{}
	for _, c := range list {
		m[c.ID] = c
	}
	return m
}

// Mock CRM -> contact.v1 -> Salesforce: the external ID must survive the trip.
func TestFromMockCRMContact_CarriesExternalID(t *testing.T) {
	c, err := mockcrmmap.ToContact(loadMockCRMFixture(t)["c1"])
	if err != nil {
		t.Fatal(err)
	}
	sf := FromContact(c)
	if sf.NexusExternalID != "c1" || sf.LastName != "Raman" || sf.Email != "priya@acme.com" {
		t.Errorf("unexpected: %+v", sf)
	}
}
