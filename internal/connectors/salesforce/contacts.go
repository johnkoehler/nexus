package salesforce

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RawContact is Salesforce's Contact shape, decoded straight from the SOQL
// query response. Mapping into the canonical schema happens in
// internal/mapping.
type RawContact struct {
	ID        string `json:"Id"`
	FirstName string `json:"FirstName"`
	LastName  string `json:"LastName"`
	Email     string `json:"Email"`
	Phone     string `json:"Phone"`
	AccountID string `json:"AccountId"`
	// AccountName is the related Account's Name (SOQL: Account.Name), so a
	// contact can carry its company without a second query.
	AccountName    string    `json:"AccountName,omitempty"`
	SystemModstamp time.Time `json:"SystemModstamp"`

	// NexusExternalID is a custom External ID field on Contact holding the
	// source system's record ID; it is the upsert key for records Nexus
	// writes. Omitted when empty so SOQL query results are unaffected.
	NexusExternalID string `json:"Nexus_External_Id__c,omitempty"`

	// AccountExternalID, when AccountID is empty, links the contact to the
	// Account holding this Nexus_External_Id__c (a REST relationship
	// reference), so Nexus never needs the Account's Salesforce Id.
	AccountExternalID string `json:"AccountExternalId,omitempty"`
}

// UnmarshalJSON accepts Salesforce's datetime format, "2026-12-09T13:54:50.000+0000"
// (offset without a colon), as well as RFC 3339, which is what Nexus itself
// marshals (run payloads, fixtures) and so what replay feeds back in.
func (c *RawContact) UnmarshalJSON(data []byte) error {
	type plain RawContact // drops this method, avoiding recursion
	aux := struct {
		*plain
		SystemModstamp string `json:"SystemModstamp"`
		Account        *struct {
			Name string `json:"Name"`
		} `json:"Account"` // SOQL relationship result
	}{plain: (*plain)(c)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	if aux.Account != nil {
		c.AccountName = aux.Account.Name
	}
	t, err := parseSalesforceTime(aux.SystemModstamp)
	if err != nil {
		return fmt.Errorf("SystemModstamp: %w", err)
	}
	c.SystemModstamp = t
	return nil
}

var salesforceTimeLayouts = []string{
	"2006-01-02T15:04:05.000Z0700", // Salesforce: ...50.000+0000
	"2006-01-02T15:04:05Z0700",
	time.RFC3339Nano,
}

func parseSalesforceTime(s string) (time.Time, error) {
	if s == "" {
		return time.Time{}, nil
	}
	var firstErr error
	for _, layout := range salesforceTimeLayouts {
		t, err := time.Parse(layout, s)
		if err == nil {
			return t.UTC(), nil
		}
		if firstErr == nil {
			firstErr = err
		}
	}
	return time.Time{}, firstErr
}

type queryResponse struct {
	Records []RawContact `json:"records"`
}

// PollContacts returns Contacts modified strictly after since, ordered
// oldest-first so the caller can advance its cursor incrementally.
func (c *Client) PollContacts(ctx context.Context, since time.Time) ([]RawContact, error) {
	soql := fmt.Sprintf(
		"SELECT Id, FirstName, LastName, Email, Phone, AccountId, Account.Name, SystemModstamp, Nexus_External_Id__c FROM Contact WHERE SystemModstamp > %s ORDER BY SystemModstamp ASC",
		soqlDateTime(since),
	)

	endpoint := fmt.Sprintf("%s/services/data/%s/query?q=%s", strings.TrimRight(c.baseURL, "/"), apiVersion, url.QueryEscape(soql))

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build salesforce query request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query salesforce contacts: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("query salesforce contacts: unexpected status %s: %s", resp.Status, strings.TrimSpace(string(detail)))
	}

	var parsed queryResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode salesforce query response: %w", err)
	}

	return parsed.Records, nil
}

// soqlDateTime formats t as a SOQL datetime literal (ISO-8601, unquoted).
func soqlDateTime(t time.Time) string {
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}
