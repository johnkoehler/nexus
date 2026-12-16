package salesforce

import (
	"testing"
	"time"

	connector "nexus/internal/connectors/salesforce"
	"nexus/internal/schemas"
)

func TestOrganisationMapping(t *testing.T) {
	at := time.Date(2026, 12, 9, 13, 54, 50, 0, time.UTC)
	o, err := ToOrganisation(connector.RawAccount{ID: "001A", Name: " Acme ", Website: "https://acme.test", Phone: "555", Industry: "Tech", SystemModstamp: at})
	if err != nil || o.Name != "Acme" || o.SourceSystem != "salesforce" || o.ExternalID != "001A" || o.Industry != "Tech" {
		t.Fatalf("%+v %v", o, err)
	}
	if _, err := ToOrganisation(connector.RawAccount{ID: "001B", SystemModstamp: at}); err == nil {
		t.Fatal("a nameless account must fail validation")
	}
	acct := FromOrganisation(schemas.Organisation{ExternalID: "o1", Name: "Acme", Website: "w"})
	if acct.NexusExternalID != "o1" || acct.Name != "Acme" || acct.Website != "w" {
		t.Fatalf("%+v", acct)
	}
}

func TestContactCarriesItsAccount(t *testing.T) {
	c, err := ToContact(connector.RawContact{ID: "003A", LastName: "L", Email: "a@b.test", AccountID: "001A", AccountName: "Acme", SystemModstamp: time.Now()})
	if err != nil || c.OrganisationExternalID != "001A" || c.Company != "Acme" {
		t.Fatalf("%+v %v", c, err)
	}
	if raw := FromContact(schemas.Contact{ExternalID: "c1", LastName: "L", OrganisationExternalID: "o1"}); raw.AccountExternalID != "o1" {
		t.Fatalf("%+v", raw)
	}
}
