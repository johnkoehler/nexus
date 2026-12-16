package mapping

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"nexus/internal/connectors/mockcrm"
)

func loadFixture(t *testing.T) map[string]mockcrm.RawContact {
	t.Helper()
	b, err := os.ReadFile("../../testdata/mockcrm_contacts.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var list []mockcrm.RawContact
	if err := json.Unmarshal(b, &list); err != nil {
		t.Fatalf("parse fixture: %v", err)
	}
	m := map[string]mockcrm.RawContact{}
	for _, c := range list {
		m[c.ID] = c
	}
	return m
}

func TestFromMockCRMContact_Fixture(t *testing.T) {
	fx := loadFixture(t)

	t.Run("full contact", func(t *testing.T) {
		got, err := FromMockCRMContact(fx["c1"])
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if got.FirstName != "Priya" || got.LastName != "Raman" {
			t.Errorf("name = %q %q", got.FirstName, got.LastName)
		}
		if got.SourceSystem != "mockcrm" || got.ExternalID != "c1" || got.Company != "Acme Corp" {
			t.Errorf("unexpected: %+v", got)
		}
		if len(got.Notes) != 1 || got.Notes[0].Text != "Prefers email over calls." ||
			!got.Notes[0].At.Equal(time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)) {
			t.Errorf("notes = %+v", got.Notes)
		}
		if got.LastContactedAt.IsZero() || got.SourceUpdatedAt.IsZero() {
			t.Errorf("timestamps not parsed: %+v", got)
		}
	})

	t.Run("no phone, no notes, never contacted", func(t *testing.T) {
		got, err := FromMockCRMContact(fx["c4"])
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if got.Phone != "" || len(got.Notes) != 0 || !got.LastContactedAt.IsZero() {
			t.Errorf("unexpected: %+v", got)
		}
	})

	t.Run("malformed note fails mapping", func(t *testing.T) {
		if _, err := FromMockCRMContact(fx["c9"]); err == nil {
			t.Fatalf("err = nil, want a bad-note error")
		}
	})
}

func TestSplitNameAndNotes(t *testing.T) {
	tests := []struct{ in, first, last string }{
		{"Priya Raman", "Priya", "Raman"},
		{"Mary Jane Watson", "Mary Jane", "Watson"},
		{"Cher", "", "Cher"},
		{"  Padded Name  ", "Padded", "Name"},
	}
	for _, tt := range tests {
		if f, l := splitName(tt.in); f != tt.first || l != tt.last {
			t.Errorf("splitName(%q) = %q, %q; want %q, %q", tt.in, f, l, tt.first, tt.last)
		}
	}

	n, err := parseNote("2026-12-08T10:00:00.000Z|call | then email")
	if err != nil || n.Text != "call | then email" {
		t.Errorf("parseNote kept pipes wrong: %+v, %v", n, err)
	}
}

func TestToSalesforce_CarriesExternalID(t *testing.T) {
	c, err := FromMockCRMContact(loadFixture(t)["c1"])
	if err != nil {
		t.Fatal(err)
	}
	sf := ToSalesforce(c)
	if sf.NexusExternalID != "c1" || sf.LastName != "Raman" || sf.Email != "priya@acme.com" {
		t.Errorf("unexpected: %+v", sf)
	}
}
