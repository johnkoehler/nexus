package crm

import (
	"testing"
	"time"

	"nexus/internal/connectors/salesforce"
	schema "nexus/internal/schemas/crm"
)

func TestFromSalesforce(t *testing.T) {
	modstamp := time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		raw     salesforce.RawContact
		wantErr bool
	}{
		{
			name: "valid contact maps cleanly",
			raw: salesforce.RawContact{
				ID: "003Salesforce01", FirstName: "Ada", LastName: "Lovelace",
				Email: "ada@example.com", Phone: "555-0100", SystemModstamp: modstamp,
			},
		},
		{
			name:    "missing email fails validation",
			raw:     salesforce.RawContact{ID: "003Salesforce02", FirstName: "Grace", LastName: "Hopper", SystemModstamp: modstamp},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := FromSalesforce(tt.raw)
			if (err != nil) != tt.wantErr {
				t.Fatalf("FromSalesforce() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr {
				return
			}
			if got.SourceSystem != "salesforce" || got.ExternalID != tt.raw.ID {
				t.Errorf("unexpected identity: %+v", got)
			}
		})
	}
}

func TestToSAPling(t *testing.T) {
	c := schema.Contact{SourceSystem: "mockcrm", ExternalID: "c1", FirstName: "Ada", LastName: "Lovelace", Email: "ada@example.com", Company: "Analytical Engines", Phone: "555"}
	got := ToSAPling(c)
	if got.Name != "Analytical Engines" || got.Email != "ada@example.com" || got.ExternalRef != "mockcrm:c1" {
		t.Fatalf("got %+v", got)
	}
	c.Company = ""
	if got := ToSAPling(c); got.Name != "Ada Lovelace" {
		t.Fatalf("no company: name = %q", got.Name)
	}
	c.FirstName = ""
	if got := ToSAPling(c); got.Name != "Lovelace" {
		t.Fatalf("single name: name = %q", got.Name)
	}
}

func TestToMockCRM(t *testing.T) {
	c := schema.Contact{FirstName: "Ada", LastName: "Lovelace", Email: "ada@example.com", Phone: "555", Company: "ignored"}
	got := ToMockCRM(c)
	if got.Name != "Ada Lovelace" || got.Email != "ada@example.com" || got.Phone != "555" {
		t.Fatalf("got %+v", got)
	}
}
