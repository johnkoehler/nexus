package salesforce

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"
)

func TestClient_PollContacts(t *testing.T) {
	fixture, err := os.ReadFile("../../../testdata/salesforce_contacts.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var gotAuth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "test-token", srv.Client())

	contacts, err := client.PollContacts(context.Background(), time.Time{})
	if err != nil {
		t.Fatalf("PollContacts: %v", err)
	}

	if gotAuth != "Bearer test-token" {
		t.Errorf("Authorization header = %q, want %q", gotAuth, "Bearer test-token")
	}

	if len(contacts) != 2 {
		t.Fatalf("len(contacts) = %d, want 2", len(contacts))
	}

	first := contacts[0]
	if first.ID != "003Salesforce01" || first.Email != "ada@example.com" {
		t.Errorf("unexpected first contact: %+v", first)
	}
	if first.SystemModstamp.IsZero() {
		t.Errorf("SystemModstamp not parsed")
	}
}
