package crm

import (
	"testing"
	"time"

	"nexus/internal/connectors/salesforce"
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
