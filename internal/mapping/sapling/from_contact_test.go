package sapling

import (
	"testing"

	"nexus/internal/schemas"
)

func TestFromContact(t *testing.T) {
	c := schemas.Contact{SourceSystem: "mockcrm", ExternalID: "c1", FirstName: "Ada", LastName: "Lovelace", Email: "ada@example.com", Company: "Analytical Engines", Phone: "555"}
	got := FromContact(c)
	if got.Name != "Analytical Engines" || got.Email != "ada@example.com" || got.ExternalRef != "mockcrm:c1" {
		t.Fatalf("got %+v", got)
	}
	c.Company = ""
	if got := FromContact(c); got.Name != "Ada Lovelace" {
		t.Fatalf("no company: name = %q", got.Name)
	}
	c.FirstName = ""
	if got := FromContact(c); got.Name != "Lovelace" {
		t.Fatalf("single name: name = %q", got.Name)
	}
}
