package salesforce

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestRawAccount_DecodesSalesforceTimestamp(t *testing.T) {
	var a RawAccount
	if err := json.Unmarshal([]byte(`{"Id":"001A","Name":"Acme","SystemModstamp":"2026-12-09T13:54:50.000+0000","Nexus_External_Id__c":"o1"}`), &a); err != nil {
		t.Fatal(err)
	}
	if !a.SystemModstamp.Equal(time.Date(2026, 12, 9, 13, 54, 50, 0, time.UTC)) || a.NexusExternalID != "o1" {
		t.Fatalf("%+v", a)
	}
}

func TestClient_PollAndGetAccounts(t *testing.T) {
	var queries []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.Query().Get("q"))
		w.Write([]byte(`{"records":[{"Id":"001A","Name":"Acme","Website":"https://acme.test","SystemModstamp":"2026-12-09T13:54:50.000+0000"}]}`))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok", srv.Client())

	got, err := c.PollAccounts(context.Background(), time.Time{})
	if err != nil || len(got) != 1 || got[0].Name != "Acme" || !strings.Contains(queries[0], "FROM Account WHERE SystemModstamp >") {
		t.Fatalf("poll: %+v %v %q", got, err, queries)
	}
	if a, err := c.GetAccount(context.Background(), "001A"); err != nil || a.ID != "001A" || !strings.Contains(queries[1], "WHERE Id = '001A'") {
		t.Fatalf("get: %+v %v %q", a, err, queries)
	}
	if _, err := c.GetAccount(context.Background(), "x' OR Name != '"); err == nil {
		t.Fatal("ids must be validated, not interpolated")
	}
}

func TestClient_UpsertContactAndAccountBodies(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		got = append(got, r.URL.Path+" "+string(b))
		w.WriteHeader(204)
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok", srv.Client())
	ctx := context.Background()

	_ = c.UpsertContact(ctx, RawContact{LastName: "L", NexusExternalID: "c1", AccountExternalID: "o1"})
	_ = c.UpsertContact(ctx, RawContact{LastName: "L", NexusExternalID: "c2", AccountID: "001HOG", AccountExternalID: "ignored"})
	_ = c.UpsertContact(ctx, RawContact{LastName: "L", NexusExternalID: "c3"})
	_ = c.UpsertAccount(ctx, RawAccount{Name: "Acme", NexusExternalID: "o1"})

	if !strings.Contains(got[0], `"Account":{"Nexus_External_Id__c":"o1"}`) || strings.Contains(got[0], "AccountId") {
		t.Errorf("relationship reference: %s", got[0])
	}
	if !strings.Contains(got[1], `"AccountId":"001HOG"`) || strings.Contains(got[1], `"Account"`) {
		t.Errorf("plain AccountId must win: %s", got[1])
	}
	if strings.Contains(got[2], "Account") {
		t.Errorf("no account, no account field: %s", got[2])
	}
	if !strings.Contains(got[3], "/sobjects/Account/Nexus_External_Id__c/o1") || !strings.Contains(got[3], `"Name":"Acme"`) {
		t.Errorf("account upsert: %s", got[3])
	}
}

func TestRawContact_DecodesAccountName(t *testing.T) {
	var c RawContact
	if err := json.Unmarshal([]byte(`{"Id":"003A","LastName":"L","AccountId":"001A","Account":{"attributes":{},"Name":"Acme"},"SystemModstamp":"2026-12-09T13:54:50.000+0000"}`), &c); err != nil {
		t.Fatal(err)
	}
	if c.AccountName != "Acme" || c.AccountID != "001A" {
		t.Fatalf("%+v", c)
	}
	// Replay round trip keeps it.
	b, _ := json.Marshal(c)
	var back RawContact
	if err := json.Unmarshal(b, &back); err != nil || back.AccountName != "Acme" {
		t.Fatalf("round trip: %+v %v", back, err)
	}
}
