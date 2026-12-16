package sapling

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeERP is a minimal customers endpoint with the real ERP's de-dup-on-externalRef semantics.
type fakeERP struct {
	customers map[string]RawCustomer // by externalRef
	patches   []string
	ifMatch   string
}

func (f *fakeERP) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("X-API-Key") != "k" {
			w.WriteHeader(401)
			return
		}
		switch {
		case r.Method == "POST" && r.URL.Path == "/api/customers":
			var in RawCustomer
			_ = json.NewDecoder(r.Body).Decode(&in)
			if c, ok := f.customers[in.ExternalRef]; ok {
				_ = json.NewEncoder(w).Encode(c)
				return
			}
			in.ID, in.Version = "cus_1", 1
			f.customers[in.ExternalRef] = in
			w.WriteHeader(201)
			_ = json.NewEncoder(w).Encode(in)
		case r.Method == "PATCH" && strings.HasPrefix(r.URL.Path, "/api/customers/"):
			f.ifMatch = r.Header.Get("If-Match")
			var in RawCustomer
			_ = json.NewDecoder(r.Body).Decode(&in)
			for ref, c := range f.customers {
				if c.ID == strings.TrimPrefix(r.URL.Path, "/api/customers/") {
					c.Name, c.Email, c.Version = in.Name, in.Email, c.Version+1
					f.customers[ref] = c
					f.patches = append(f.patches, c.Name)
					_ = json.NewEncoder(w).Encode(c)
					return
				}
			}
			w.WriteHeader(404)
		default:
			t.Errorf("unexpected %s %s", r.Method, r.URL)
			w.WriteHeader(500)
		}
	})
}

func TestUpsertCustomer_CreateThenUpdateThenNoop(t *testing.T) {
	f := &fakeERP{customers: map[string]RawCustomer{}}
	srv := httptest.NewServer(f.handler(t))
	defer srv.Close()
	c := NewClient(srv.URL, "k", nil)
	ctx := context.Background()
	raw := RawCustomer{Name: "Acme", Email: "a@x.test", ExternalRef: "mockcrm:c1"}

	if err := c.UpsertCustomer(ctx, raw); err != nil || len(f.patches) != 0 {
		t.Fatalf("create: %v patches=%v", err, f.patches)
	}
	if err := c.UpsertCustomer(ctx, raw); err != nil || len(f.patches) != 0 {
		t.Fatalf("unchanged re-upsert must not PATCH: %v patches=%v", err, f.patches)
	}
	raw.Name = "Acme 2"
	if err := c.UpsertCustomer(ctx, raw); err != nil || len(f.patches) != 1 || f.patches[0] != "Acme 2" {
		t.Fatalf("update: %v patches=%v", err, f.patches)
	}
	if f.ifMatch != `"1"` {
		t.Errorf("If-Match = %q, want the version just read", f.ifMatch)
	}
}

func TestUpsertCustomer_Errors(t *testing.T) {
	srv := httptest.NewServer((&fakeERP{customers: map[string]RawCustomer{}}).handler(t))
	defer srv.Close()
	if err := NewClient(srv.URL, "wrong", nil).UpsertCustomer(context.Background(), RawCustomer{Name: "A", ExternalRef: "r"}); err == nil {
		t.Fatal("bad key must fail")
	}
	if err := NewClient(srv.URL, "k", nil).UpsertCustomer(context.Background(), RawCustomer{Name: "A"}); err == nil {
		t.Fatal("missing external ref must fail")
	}
}
