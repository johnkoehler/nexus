package salesforce

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// Ping checks reachability, the access token, and read access to Contact
// (what the sync needs) with a one-row query.
func (c *Client) Ping(ctx context.Context) error {
	soql := "SELECT Id FROM Contact LIMIT 1"
	endpoint := fmt.Sprintf("%s/services/data/%s/query?q=%s", strings.TrimRight(c.baseURL, "/"), apiVersion, url.QueryEscape(soql))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("build salesforce ping: %w", err)
	}
	req.Header.Set("Authorization", "Bearer "+c.accessToken)
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("salesforce ping: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return nil
	}
	detail, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	err = fmt.Errorf("salesforce ping: %s: %s", resp.Status, strings.TrimSpace(string(detail)))
	if resp.StatusCode == http.StatusUnauthorized {
		err = fmt.Errorf("%w -- the access token is expired or invalid; run scripts/sf-token.sh, then restart Nexus (.env is only read at startup)", err)
	}
	return err
}
