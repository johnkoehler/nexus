package sapling

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"sync"
)

// RawCustomer is the ERP's Customer shape, limited to the fields Nexus
// reads or writes. The ERP is the system of record for everything else
// (credit limit, payment terms, blocked, ...), so those are never sent and an
// update never overwrites them.
type RawCustomer struct {
	ID         string `json:"id,omitempty"`
	CustomerNo string `json:"customerNo,omitempty"`
	Name       string `json:"name"`
	Email      string `json:"email"`
	// ExternalRef is the caller's own key for the customer. The ERP has no
	// native upsert, so Nexus creates with it (the ERP returns the existing
	// customer on a repeated ref) and patches when the customer existed.
	ExternalRef string `json:"externalRef,omitempty"`
	Version     int64  `json:"version,omitempty"`
}

// UpsertCustomer creates the customer, or updates name and email of the one
// already holding raw.ExternalRef. Safe to retry: the ERP de-duplicates on
// externalRef, and an update that changes nothing is skipped.
func (c *Client) UpsertCustomer(ctx context.Context, raw RawCustomer) error {
	if raw.ExternalRef == "" {
		return fmt.Errorf("upsert sapling customer: external ref is required")
	}
	var got RawCustomer
	status, err := c.do(ctx, http.MethodPost, "/api/customers", nil, map[string]any{
		"name": raw.Name, "email": raw.Email, "externalRef": raw.ExternalRef,
	}, &got)
	if err != nil {
		return fmt.Errorf("create sapling customer %s: %w", raw.ExternalRef, err)
	}
	if status == http.StatusCreated || (got.Name == raw.Name && got.Email == raw.Email) {
		return nil
	}
	// Existing customer: update, guarded by the version we just read so a
	// concurrent ERP-side edit is reported (412) rather than overwritten.
	_, err = c.do(ctx, http.MethodPatch, "/api/customers/"+url.PathEscape(got.ID),
		map[string]string{"If-Match": etag(got.Version)},
		map[string]any{"name": raw.Name, "email": raw.Email}, nil)
	if err != nil {
		return fmt.Errorf("update sapling customer %s: %w", got.ID, err)
	}
	return nil
}

// FixtureSink is an offline stand-in for the ERP: it upserts into memory by
// external ref. Nexus uses it when no ERP is configured, and tests use it to
// assert what would have been written.
type FixtureSink struct {
	mu        sync.Mutex
	customers map[string]RawCustomer
	order     []string
}

func NewFixtureSink() *FixtureSink { return &FixtureSink{} }

func (f *FixtureSink) UpsertCustomer(_ context.Context, raw RawCustomer) error {
	if raw.ExternalRef == "" {
		return fmt.Errorf("upsert sapling customer: external ref is required")
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.customers == nil {
		f.customers = make(map[string]RawCustomer)
	}
	if _, ok := f.customers[raw.ExternalRef]; !ok {
		f.order = append(f.order, raw.ExternalRef)
	}
	f.customers[raw.ExternalRef] = raw
	return nil
}

func (f *FixtureSink) Customers() []RawCustomer {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]RawCustomer, 0, len(f.order))
	for _, ref := range f.order {
		out = append(out, f.customers[ref])
	}
	return out
}
