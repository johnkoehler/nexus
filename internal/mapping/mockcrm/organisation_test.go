package mockcrm

import (
	"testing"

	connector "nexus/internal/connectors/mockcrm"
	"nexus/internal/schemas"
)

func TestOrganisationMapping(t *testing.T) {
	o, err := ToOrganisation(connector.RawOrganisation{ID: "o1", Name: "Acme", Website: "w", Industry: "Tech", UpdatedAt: "2026-12-14T08:00:00.000Z"})
	if err != nil || o.SourceSystem != "mockcrm" || o.ExternalID != "o1" || o.Name != "Acme" || o.SourceUpdatedAt.IsZero() {
		t.Fatalf("%+v %v", o, err)
	}
	if _, err := ToOrganisation(connector.RawOrganisation{ID: "o2", Name: "X", UpdatedAt: "garbage"}); err == nil {
		t.Fatal("bad timestamp must fail")
	}
	if w := FromOrganisation(o); w.Name != "Acme" || w.Website != "w" || w.Industry != "Tech" {
		t.Fatalf("%+v", w)
	}
}

func TestContactCarriesItsOrganisation(t *testing.T) {
	c, err := ToContact(connector.RawContact{ID: "c1", Name: "Ada Lovelace", Email: "a@b.test", Company: "Acme", OrganisationID: "o1", UpdatedAt: "2026-12-14T08:00:00.000Z"})
	if err != nil || c.OrganisationExternalID != "o1" || c.Company != "Acme" {
		t.Fatalf("%+v %v", c, err)
	}
	if w := FromContact(schemas.Contact{FirstName: "A", LastName: "B", Company: "Acme"}); w.Company != "Acme" || w.OrganisationID != "" {
		t.Fatalf("%+v", w)
	}
}
