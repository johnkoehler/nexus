// Package salesforce isolates the Salesforce REST/SOQL API shape and auth
// behind a small client. Workflows never see raw Salesforce JSON directly.
package salesforce

import "net/http"

const apiVersion = "v59.0"

// SourceSystem is the name Salesforce records carry in canonical schemas,
// run history and idempotency keys.
const SourceSystem = "salesforce"

// Client is a minimal Salesforce REST API client scoped to what the sync
// workflow needs (querying Contacts). Auth is a pre-obtained access token;
// the OAuth flow to get one is out of scope for this skeleton.
type Client struct {
	baseURL     string
	accessToken string
	httpClient  *http.Client
}

func NewClient(baseURL, accessToken string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{baseURL: baseURL, accessToken: accessToken, httpClient: httpClient}
}
