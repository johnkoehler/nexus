package mapping

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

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
		if got.SourceUpdatedAt.IsZero() {
			t.Errorf("timestamp not parsed: %+v", got)
		}
	})

	t.Run("no phone", func(t *testing.T) {
		got, err := FromMockCRMContact(fx["c4"])
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		if got.Phone != "" {
			t.Errorf("unexpected: %+v", got)
		}
	})

	// Notes and last-contacted are CRM-only: they don't affect the canonical
	// contact, so a malformed note no longer fails mapping and touching a note
	// doesn't change the idempotency fingerprint (no pointless re-sync).
	t.Run("CRM-only fields don't reach the canonical contact", func(t *testing.T) {
		got, err := FromMockCRMContact(fx["c9"])
		if err != nil {
			t.Fatalf("err = %v", err)
		}
		edited := fx["c1"]
		a, _ := FromMockCRMContact(edited)
		edited.Notes = append(edited.Notes, "2026-12-15T10:00:00.000Z|a brand new note")
		edited.LastContactedAt = "2026-12-15T10:00:00.000Z"
		b, _ := FromMockCRMContact(edited)
		if !reflect.DeepEqual(a.Fingerprint(), b.Fingerprint()) || got.LastName != "Cher" {
			t.Errorf("fingerprints differ after a notes-only edit:\n%+v\n%+v", a.Fingerprint(), b.Fingerprint())
		}
	})
}

func TestSplitName(t *testing.T) {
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
