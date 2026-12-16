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
// internal/mapping/crm.
type RawContact struct {
	ID             string    `json:"Id"`
	FirstName      string    `json:"FirstName"`
	LastName       string    `json:"LastName"`
	Email          string    `json:"Email"`
	Phone          string    `json:"Phone"`
	AccountID      string    `json:"AccountId"`
	SystemModstamp time.Time `json:"SystemModstamp"`

	// NexusExternalID is a custom External ID field on Contact holding the
	// source system's record ID; it is the upsert key for records Nexus
	// writes. Omitted when empty so SOQL query results are unaffected.
	NexusExternalID string `json:"Nexus_External_Id__c,omitempty"`
}

type queryResponse struct {
	Records []RawContact `json:"records"`
}

// PollContacts returns Contacts modified strictly after since, ordered
// oldest-first so the caller can advance its cursor incrementally.
func (c *Client) PollContacts(ctx context.Context, since time.Time) ([]RawContact, error) {
	soql := fmt.Sprintf(
		"SELECT Id, FirstName, LastName, Email, Phone, AccountId, SystemModstamp, Nexus_External_Id__c FROM Contact WHERE SystemModstamp > %s ORDER BY SystemModstamp ASC",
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
