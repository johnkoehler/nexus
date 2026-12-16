package mockcrm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestClient_PollContacts_FixtureAndAuth(t *testing.T) {
	fixture, err := os.ReadFile("../../../testdata/mockcrm_contacts.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var gotAuth, gotSince string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		gotSince = r.URL.Query().Get("updated_since")
		w.Header().Set("Content-Type", "application/json")
		w.Write(fixture)
	}))
	defer srv.Close()

	client := NewClient(srv.URL, "tok", srv.Client())
	since := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)

	got, err := client.PollContacts(context.Background(), since)
	if err != nil {
		t.Fatalf("PollContacts: %v", err)
	}
	if gotAuth != "Bearer tok" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotSince != "2026-12-01T00:00:00.000Z" {
		t.Errorf("updated_since = %q", gotSince)
	}
	if len(got) != 3 || got[0].ID != "c1" {
		t.Errorf("unexpected contacts: %+v", got)
	}
}

func TestClient_PollContacts_PaginatesAndSortsByUpdatedAt(t *testing.T) {
	const total = 250
	// Server order is created_at order, which here is the REVERSE of updatedAt order.
	all := make([]RawContact, total)
	for i := range all {
		all[i] = RawContact{
			ID:        fmt.Sprintf("c%03d", i),
			UpdatedAt: time.Date(2026, 12, 14, 0, 0, total-i, 0, time.UTC).Format("2006-01-02T15:04:05.000Z"),
		}
	}
	requests := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
		end := min(offset+limit, total)
		json.NewEncoder(w).Encode(all[min(offset, total):end])
	}))
	defer srv.Close()

	got, err := NewClient(srv.URL, "t", srv.Client()).PollContacts(context.Background(), time.Time{})
	if err != nil {
		t.Fatalf("PollContacts: %v", err)
	}
	if len(got) != total {
		t.Fatalf("got %d contacts, want %d", len(got), total)
	}
	if requests != 3 {
		t.Errorf("requests = %d, want 3 pages", requests)
	}
	for i := 1; i < len(got); i++ {
		if got[i-1].UpdatedAt > got[i].UpdatedAt {
			t.Fatalf("not sorted by updatedAt at %d", i)
		}
	}
}

func TestClient_ErrorClassification(t *testing.T) {
	tests := []struct {
		status    int
		code      string
		wantRetry bool
	}{
		{http.StatusBadRequest, "invalid_request", false},
		{http.StatusUnauthorized, "unauthorized", false},
		{http.StatusNotFound, "not_found", false},
		{http.StatusConflict, "conflict", false},
		{http.StatusInternalServerError, "internal_error", true},
		{http.StatusServiceUnavailable, "unavailable", true},
	}
	for _, tt := range tests {
		t.Run(strconv.Itoa(tt.status), func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tt.status)
				fmt.Fprintf(w, `{"error":{"code":%q,"message":"boom"}}`, tt.code)
			}))
			defer srv.Close()

			_, err := NewClient(srv.URL, "t", srv.Client()).GetContact(context.Background(), "c1")
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Code != tt.code || apiErr.Status != tt.status {
				t.Fatalf("err = %v, want APIError %d %s", err, tt.status, tt.code)
			}
			if IsRetryable(err) != tt.wantRetry {
				t.Errorf("IsRetryable = %v, want %v", IsRetryable(err), tt.wantRetry)
			}
		})
	}

	t.Run("network failure is retryable", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		url := srv.URL
		srv.Close()
		err := NewClient(url, "t", nil).Health(context.Background())
		if err == nil || !IsRetryable(err) {
			t.Errorf("err = %v, want retryable network error", err)
		}
	})
}

func TestClient_WriteContacts(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(body))
		switch {
		case r.Method == "GET":
			w.Write([]byte(`[{"id":"c1","email":"Ada@Example.com"},{"id":"c2","email":"b@example.com"}]`))
		case r.Method == "POST":
			w.WriteHeader(201)
			w.Write([]byte(`{"id":"c3"}`))
		default:
			w.Write([]byte(`{"id":"c1"}`))
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "t", srv.Client())
	ctx := context.Background()

	w := ContactWrite{Name: "Ada Lovelace", Email: "ada@example.com", Phone: "555"}
	if created, err := c.CreateContact(ctx, w); err != nil || created.ID != "c3" {
		t.Fatalf("create: %+v %v", created, err)
	}
	if _, err := c.UpdateContact(ctx, "c1", w); err != nil {
		t.Fatal(err)
	}
	if found, ok, err := c.FindContactByEmail(ctx, "ADA@example.com"); err != nil || !ok || found.ID != "c1" {
		t.Fatalf("find: %+v %v %v", found, ok, err)
	}
	if _, ok, _ := c.FindContactByEmail(ctx, "nobody@example.com"); ok {
		t.Fatal("unexpected match")
	}
	want := `POST /api/contacts {"name":"Ada Lovelace","email":"ada@example.com","phone":"555"}`
	if got[0] != want || !strings.HasPrefix(got[1], "PATCH /api/contacts/c1 ") {
		t.Fatalf("requests = %q", got)
	}
}

func TestClient_PingFailsOnBadToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer good" {
			w.WriteHeader(401)
			w.Write([]byte(`{"error":{"code":"unauthorized","message":"missing or invalid bearer token"}}`))
			return
		}
		w.Write([]byte(`[]`))
	}))
	defer srv.Close()
	if err := NewClient(srv.URL, "good", srv.Client()).Ping(context.Background()); err != nil {
		t.Fatal(err)
	}
	err := NewClient(srv.URL, "bad", srv.Client()).Ping(context.Background())
	if err == nil || !strings.Contains(err.Error(), "MOCKCRM_API_TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

func TestClient_Organisations(t *testing.T) {
	var got []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = append(got, r.Method+" "+r.URL.Path+" "+string(body))
		switch r.Method {
		case "GET":
			w.Write([]byte(`[{"id":"o1","name":"Acme"},{"id":"o2","name":"Hogwarts","updatedAt":"2026-12-01T00:00:00.000Z"}]`))
		case "POST":
			w.WriteHeader(201)
			w.Write([]byte(`{"id":"o3"}`))
		default:
			w.Write([]byte(`{"id":"o1"}`))
		}
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "t", srv.Client())
	ctx := context.Background()
	w := OrganisationWrite{Name: "Acme", Website: "https://acme.test"}

	if o, err := c.CreateOrganisation(ctx, w); err != nil || o.ID != "o3" {
		t.Fatalf("create: %+v %v", o, err)
	}
	if _, err := c.UpdateOrganisation(ctx, "o1", w); err != nil {
		t.Fatal(err)
	}
	if o, ok, err := c.FindOrganisationByName(ctx, "HOGWARTS"); err != nil || !ok || o.ID != "o2" {
		t.Fatalf("find: %+v %v %v", o, ok, err)
	}
	if _, ok, _ := c.FindOrganisationByName(ctx, "Nobody"); ok {
		t.Fatal("unexpected match")
	}
	if all, err := c.PollOrganisations(ctx, time.Time{}); err != nil || len(all) != 2 {
		t.Fatalf("poll: %+v %v", all, err)
	}
	if !strings.HasPrefix(got[0], `POST /api/organisations {"name":"Acme","website":"https://acme.test","phone":"","industry":""}`) || !strings.HasPrefix(got[1], "PATCH /api/organisations/o1 ") {
		t.Fatalf("requests = %q", got)
	}
}
