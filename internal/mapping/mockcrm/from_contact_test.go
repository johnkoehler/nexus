package mockcrm

import (
	"testing"

	"nexus/internal/schemas"
)

func TestFromContact(t *testing.T) {
	c := schemas.Contact{FirstName: "Ada", LastName: "Lovelace", Email: "ada@example.com", Phone: "555", Company: "ignored"}
	got := FromContact(c)
	if got.Name != "Ada Lovelace" || got.Email != "ada@example.com" || got.Phone != "555" {
		t.Fatalf("got %+v", got)
	}
}
