package salesforce

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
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

func TestRawContact_DecodesSalesforceAndRFC3339Timestamps(t *testing.T) {
	want := time.Date(2026, 12, 9, 13, 54, 50, 0, time.UTC)
	for _, ts := range []string{"2026-12-09T13:54:50.000+0000", "2026-12-09T13:54:50.000Z", "2026-12-09T13:54:50Z", "2026-12-09T15:54:50+02:00"} {
		var c RawContact
		if err := json.Unmarshal([]byte(`{"Id":"003X","LastName":"L","Nexus_External_Id__c":"c1","SystemModstamp":"`+ts+`"}`), &c); err != nil {
			t.Fatalf("%s: %v", ts, err)
		}
		if !c.SystemModstamp.Equal(want) || c.ID != "003X" || c.LastName != "L" || c.NexusExternalID != "c1" {
			t.Errorf("%s: got %+v", ts, c)
		}
	}
	// Round trip (run payloads are marshalled, then replayed).
	b, _ := json.Marshal(RawContact{ID: "1", SystemModstamp: want})
	var back RawContact
	if err := json.Unmarshal(b, &back); err != nil || !back.SystemModstamp.Equal(want) {
		t.Fatalf("round trip: %+v %v", back, err)
	}
	if err := json.Unmarshal([]byte(`{"SystemModstamp":"nope"}`), &back); err == nil {
		t.Fatal("garbage timestamp must fail")
	}
}

func TestClient_Ping(t *testing.T) {
	status := http.StatusOK
	var gotAuth, gotQuery string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotQuery = r.Header.Get("Authorization"), r.URL.Query().Get("q")
		w.WriteHeader(status)
		w.Write([]byte(`[{"message":"Session expired or invalid","errorCode":"INVALID_SESSION_ID"}]`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok", srv.Client())

	if err := c.Ping(context.Background()); err != nil || gotAuth != "Bearer tok" || gotQuery != "SELECT Id FROM Contact LIMIT 1" {
		t.Fatalf("ok ping: %v auth=%q q=%q", err, gotAuth, gotQuery)
	}
	status = http.StatusUnauthorized
	err := c.Ping(context.Background())
	if err == nil || !strings.Contains(err.Error(), "INVALID_SESSION_ID") || !strings.Contains(err.Error(), "sf-token.sh") {
		t.Fatalf("401 should explain how to fix: %v", err)
	}
}
