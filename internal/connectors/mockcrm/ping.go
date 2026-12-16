package mockcrm

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"
)

// Ping checks reachability AND the bearer token with a one-row authenticated
// read. Unlike Health (unauthenticated /health), it fails on a wrong token.
func (c *Client) Ping(ctx context.Context) error {
	if _, err := c.ListContacts(ctx, time.Time{}, 1, 0); err != nil {
		var apiErr *APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
			return fmt.Errorf("%w -- MOCKCRM_API_TOKEN doesn't match the token Mock CRM is running with (it prints it at startup, or set API_TOKEN there); restart Nexus after changing .env", err)
		}
		return err
	}
	return nil
}
