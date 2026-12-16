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

// RawAccount is Salesforce's Account shape (the fields Nexus syncs). Accounts
// are Salesforce's companies; they map to organisation.v1.
type RawAccount struct {
	ID             string    `json:"Id"`
	Name           string    `json:"Name"`
	Website        string    `json:"Website"`
	Phone          string    `json:"Phone"`
	Industry       string    `json:"Industry"`
	SystemModstamp time.Time `json:"SystemModstamp"`

	// NexusExternalID is a custom External ID field on Account holding the
	// source system's record ID: the upsert key for accounts Nexus writes.
	NexusExternalID string `json:"Nexus_External_Id__c,omitempty"`
}

// UnmarshalJSON accepts Salesforce's "+0000" datetimes as well as RFC 3339
// (see RawContact.UnmarshalJSON).
func (a *RawAccount) UnmarshalJSON(data []byte) error {
	type plain RawAccount
	aux := struct {
		*plain
		SystemModstamp string `json:"SystemModstamp"`
	}{plain: (*plain)(a)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	t, err := parseSalesforceTime(aux.SystemModstamp)
	if err != nil {
		return fmt.Errorf("SystemModstamp: %w", err)
	}
	a.SystemModstamp = t
	return nil
}

const accountFields = "Id, Name, Website, Phone, Industry, SystemModstamp, Nexus_External_Id__c"

// PollAccounts returns Accounts modified strictly after since, oldest first.
func (c *Client) PollAccounts(ctx context.Context, since time.Time) ([]RawAccount, error) {
	return c.queryAccounts(ctx, fmt.Sprintf("SELECT %s FROM Account WHERE SystemModstamp > %s ORDER BY SystemModstamp ASC", accountFields, soqlDateTime(since)))
}

// GetAccount fetches one Account by its Salesforce Id.
func (c *Client) GetAccount(ctx context.Context, id string) (RawAccount, error) {
	// Ids are alphanumeric; reject anything else rather than quote-escape it.
	for _, r := range id {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return RawAccount{}, fmt.Errorf("get salesforce account: invalid id %q", id)
		}
	}
	out, err := c.queryAccounts(ctx, fmt.Sprintf("SELECT %s FROM Account WHERE Id = '%s'", accountFields, id))
	if err != nil {
		return RawAccount{}, err
	}
	if len(out) == 0 {
		return RawAccount{}, fmt.Errorf("get salesforce account %s: not found", id)
	}
	return out[0], nil
}

func (c *Client) queryAccounts(ctx context.Context, soql string) ([]RawAccount, error) {
	endpoint := fmt.Sprintf("%s/services/data/%s/query?q=%s", strings.TrimRight(c.baseURL, "/"), apiVersion, url.QueryEscape(soql))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build salesforce query request: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("query salesforce accounts: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		detail, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return nil, fmt.Errorf("query salesforce accounts: unexpected status %s: %s", resp.Status, strings.TrimSpace(string(detail)))
	}
	var parsed struct {
		Records []RawAccount `json:"records"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, fmt.Errorf("decode salesforce account response: %w", err)
	}
	return parsed.Records, nil
}
