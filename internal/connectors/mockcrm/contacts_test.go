package mockcrm

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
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
