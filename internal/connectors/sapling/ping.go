package sapling

import (
	"context"
	"errors"
	"fmt"
	"net/http"
)

// Ping checks reachability AND the API key with a one-row authenticated read.
func (c *Client) Ping(ctx context.Context) error {
	var out struct {
		Value []RawCustomer `json:"value"`
	}
	if _, err := c.do(ctx, http.MethodGet, "/api/customers?$top=1", nil, nil, &out); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
			return fmt.Errorf("%w -- SAPLING_API_KEY doesn't match the key SAPling is running with (it prints it at startup, or set API_KEY there); restart Nexus after changing .env", err)
		}
		return err
	}
	return nil
}
