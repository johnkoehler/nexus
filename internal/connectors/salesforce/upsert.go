package salesforce

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

const externalIDField = "Nexus_External_Id__c"

// upsert PATCHes /sobjects/{sobject}/{externalIdField}/{value}, so retries
// and replays never create duplicates on the Salesforce side. body must not
// contain the external ID field itself or read-only fields.
func (c *Client) upsert(ctx context.Context, sobject, externalID string, body map[string]any) error {
	if externalID == "" {
		return fmt.Errorf("upsert salesforce %s: external id is required", sobject)
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("encode salesforce %s: %w", sobject, err)
	}

	endpoint := fmt.Sprintf("%s/services/data/%s/sobjects/%s/%s/%s",
		strings.TrimRight(c.baseURL, "/"), apiVersion, sobject, externalIDField, url.PathEscape(externalID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, endpoint, bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("build salesforce upsert request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.accessToken)
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("upsert salesforce %s: %w", sobject, err)
	}
	defer resp.Body.Close()

	// 201 = created, 204 = updated.
	if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusNoContent {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("upsert salesforce %s: unexpected status %s: %s", sobject, resp.Status, strings.TrimSpace(string(detail)))
	}
	return nil
}

func (c *Client) UpsertContact(ctx context.Context, raw RawContact) error {
	body := map[string]any{
		"FirstName": raw.FirstName, "LastName": raw.LastName, "Email": raw.Email, "Phone": raw.Phone,
	}
	switch {
	case raw.AccountID != "":
		body["AccountId"] = raw.AccountID
	case raw.AccountExternalID != "":
		body["Account"] = map[string]any{externalIDField: raw.AccountExternalID}
	}
	return c.upsert(ctx, "Contact", raw.NexusExternalID, body)
}

func (c *Client) UpsertAccount(ctx context.Context, raw RawAccount) error {
	return c.upsert(ctx, "Account", raw.NexusExternalID, map[string]any{
		"Name": raw.Name, "Website": raw.Website, "Phone": raw.Phone, "Industry": raw.Industry,
	})
}

func (c *Client) UpsertLead(ctx context.Context, raw RawLead) error {
	return c.upsert(ctx, "Lead", raw.NexusExternalID, map[string]any{
		"FirstName": raw.FirstName, "LastName": raw.LastName, "Email": raw.Email,
		"Company": raw.Company, "LeadSource": raw.LeadSource, "Status": raw.Status,
	})
}

func (c *Client) UpsertOpportunity(ctx context.Context, raw RawOpportunity) error {
	body := map[string]any{
		"Name": raw.Name, "Amount": raw.Amount, "StageName": raw.StageName,
		"Nexus_Contact_External_Id__c": raw.NexusContactExternalID,
	}
	if raw.CloseDate != "" {
		body["CloseDate"] = raw.CloseDate
	}
	return c.upsert(ctx, "Opportunity", raw.NexusExternalID, body)
}

// FixtureSink is an offline stand-in for the Salesforce sandbox: it upserts
// into memory by external ID. Nexus uses it when no sandbox is configured,
// and tests use it to assert what would have been written.
type FixtureSink struct {
	mu            sync.Mutex
	contacts      store[RawContact]
	accounts      store[RawAccount]
	leads         store[RawLead]
	opportunities store[RawOpportunity]
}

func NewFixtureSink() *FixtureSink {
	return &FixtureSink{}
}

func (f *FixtureSink) UpsertContact(_ context.Context, raw RawContact) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	// Like Salesforce, assign an Id to a record Nexus creates.
	if raw.ID == "" {
		raw.ID = "003NEXUS-" + raw.NexusExternalID
	}
	return f.contacts.put("Contact", raw.NexusExternalID, raw)
}

func (f *FixtureSink) UpsertLead(_ context.Context, raw RawLead) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.leads.put("Lead", raw.NexusExternalID, raw)
}

func (f *FixtureSink) UpsertOpportunity(_ context.Context, raw RawOpportunity) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opportunities.put("Opportunity", raw.NexusExternalID, raw)
}

func (f *FixtureSink) UpsertAccount(_ context.Context, raw RawAccount) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if raw.ID == "" {
		raw.ID = "001NEXUS-" + raw.NexusExternalID
	}
	return f.accounts.put("Account", raw.NexusExternalID, raw)
}

// AddAccount seeds an account that "already exists" in the fixture org.
func (f *FixtureSink) AddAccount(raw RawAccount) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.accounts.put("Account", raw.ID, raw)
}

func (f *FixtureSink) PollAccounts(_ context.Context, since time.Time) ([]RawAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []RawAccount
	for _, a := range f.accounts.all() {
		if a.SystemModstamp.After(since) {
			out = append(out, a)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SystemModstamp.Before(out[j].SystemModstamp) })
	return out, nil
}

func (f *FixtureSink) GetAccount(_ context.Context, id string) (RawAccount, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, a := range f.accounts.all() {
		if a.ID == id {
			return a, nil
		}
	}
	return RawAccount{}, fmt.Errorf("get salesforce account %s: not found", id)
}

func (f *FixtureSink) Accounts() []RawAccount {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.accounts.all()
}

// AddContact seeds a contact that "already exists" in the fixture org, as if
// created there by a user rather than written by Nexus: it gets a Salesforce
// ID and no Nexus external ID. PollContacts returns it.
func (f *FixtureSink) AddContact(raw RawContact) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.contacts.put("Contact", raw.ID, raw)
}

// PollContacts returns contacts modified strictly after since, oldest first,
// like the SOQL query the real client runs.
func (f *FixtureSink) PollContacts(_ context.Context, since time.Time) ([]RawContact, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []RawContact
	for _, c := range f.contacts.all() {
		if c.SystemModstamp.After(since) {
			out = append(out, c)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].SystemModstamp.Before(out[j].SystemModstamp) })
	return out, nil
}

func (f *FixtureSink) Contacts() []RawContact {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.contacts.all()
}

func (f *FixtureSink) Leads() []RawLead {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.leads.all()
}

func (f *FixtureSink) Opportunities() []RawOpportunity {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.opportunities.all()
}

// store is an insertion-ordered map keyed by external ID.
type store[T any] struct {
	m     map[string]T
	order []string
}

func (s *store[T]) put(sobject, id string, v T) error {
	if id == "" {
		return fmt.Errorf("upsert salesforce %s: external id is required", sobject)
	}
	if s.m == nil {
		s.m = make(map[string]T)
	}
	if _, ok := s.m[id]; !ok {
		s.order = append(s.order, id)
	}
	s.m[id] = v
	return nil
}

func (s *store[T]) all() []T {
	out := make([]T, 0, len(s.order))
	for _, id := range s.order {
		out = append(out, s.m[id])
	}
	return out
}
