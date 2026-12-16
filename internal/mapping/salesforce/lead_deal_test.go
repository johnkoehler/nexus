package salesforce

import (
	"testing"

	mockcrmapi "nexus/internal/connectors/mockcrm"
	mockcrmmap "nexus/internal/mapping/mockcrm"
)

func TestMockCRMLeadToSalesforce(t *testing.T) {
	base := mockcrmapi.RawLead{
		ID: "l1", Name: "Dana Whitfield", Company: "Northwind Labs", Email: "dana@northwindlabs.io",
		Source: "Web", Status: "Qualified", UpdatedAt: "2026-12-14T08:00:00.000Z",
	}

	t.Run("maps and normalizes status", func(t *testing.T) {
		l, err := mockcrmmap.ToLead(base)
		if err != nil {
			t.Fatal(err)
		}
		if l.FirstName != "Dana" || l.LastName != "Whitfield" || l.Status != "qualified" || l.LeadSource != "Web" {
			t.Errorf("unexpected: %+v", l)
		}
		sf := FromLead(l)
		if sf.NexusExternalID != "l1" || sf.Status != "Qualified" || sf.Company != "Northwind Labs" {
			t.Errorf("unexpected salesforce lead: %+v", sf)
		}
	})

	t.Run("salesforce requires company: placeholder when missing", func(t *testing.T) {
		raw := base
		raw.Company = ""
		l, err := mockcrmmap.ToLead(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := FromLead(l).Company; got != "[not provided]" {
			t.Errorf("Company = %q", got)
		}
	})

	t.Run("unknown status fails", func(t *testing.T) {
		raw := base
		raw.Status = "Bogus"
		if _, err := mockcrmmap.ToLead(raw); err == nil {
			t.Error("err = nil")
		}
	})
}

func TestMockCRMDealToSalesforce(t *testing.T) {
	base := mockcrmapi.RawDeal{
		ID: "d1", Title: "Acme annual license", Value: 48000, Stage: "Negotiation",
		ContactID: "c1", Owner: "Alice Chen", ExpectedCloseDate: "2026-12-24", UpdatedAt: "2026-12-14T08:00:00.000Z",
	}

	t.Run("maps stage, date and contact link", func(t *testing.T) {
		d, err := mockcrmmap.ToDeal(base)
		if err != nil {
			t.Fatal(err)
		}
		if d.Stage != "negotiation" || d.ContactExternalID != "c1" || d.ExpectedCloseDate.Format("2006-01-02") != "2026-12-24" {
			t.Errorf("unexpected: %+v", d)
		}
		sf := FromDeal(d)
		if sf.StageName != "Negotiation/Review" || sf.CloseDate != "2026-12-24" ||
			sf.NexusContactExternalID != "c1" || sf.NexusExternalID != "d1" || sf.Amount != 48000 {
			t.Errorf("unexpected opportunity: %+v", sf)
		}
	})

	tests := []struct {
		name   string
		mutate func(*mockcrmapi.RawDeal)
	}{
		{"unknown stage", func(r *mockcrmapi.RawDeal) { r.Stage = "Nope" }},
		{"missing contact", func(r *mockcrmapi.RawDeal) { r.ContactID = "" }},
		{"bad close date", func(r *mockcrmapi.RawDeal) { r.ExpectedCloseDate = "12/24/2026" }},
		{"negative value", func(r *mockcrmapi.RawDeal) { r.Value = -1 }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			raw := base
			tt.mutate(&raw)
			if _, err := mockcrmmap.ToDeal(raw); err == nil {
				t.Error("err = nil, want error")
			}
		})
	}
}
