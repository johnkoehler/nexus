package mockcrm

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RawOrganisation is Mock CRM's Organisation shape.
type RawOrganisation struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Website   string `json:"website,omitempty"`
	Phone     string `json:"phone,omitempty"`
	Industry  string `json:"industry,omitempty"`
	UpdatedAt string `json:"updatedAt"`
}

// OrganisationWrite is what Nexus writes to an organisation. Empty fields are
// sent as empty (the source system is the master of what it syncs).
type OrganisationWrite struct {
	Name     string `json:"name"`
	Website  string `json:"website"`
	Phone    string `json:"phone"`
	Industry string `json:"industry"`
}

func (c *Client) GetOrganisation(ctx context.Context, id string) (RawOrganisation, error) {
	return getOne[RawOrganisation](ctx, c, "organisations", id)
}

// PollOrganisations returns every organisation updated after since, oldest first.
func (c *Client) PollOrganisations(ctx context.Context, since time.Time) ([]RawOrganisation, error) {
	return pollAll(ctx, c, "organisations", since, func(r RawOrganisation) (string, string) { return r.UpdatedAt, r.ID })
}

func (c *Client) CreateOrganisation(ctx context.Context, w OrganisationWrite) (RawOrganisation, error) {
	var out RawOrganisation
	if err := c.do(ctx, http.MethodPost, "/api/organisations", nil, jsonBody(w), &out); err != nil {
		return RawOrganisation{}, fmt.Errorf("create organisation: %w", err)
	}
	return out, nil
}

func (c *Client) UpdateOrganisation(ctx context.Context, id string, w OrganisationWrite) (RawOrganisation, error) {
	var out RawOrganisation
	if err := c.do(ctx, http.MethodPatch, "/api/organisations/"+url.PathEscape(id), nil, jsonBody(w), &out); err != nil {
		return RawOrganisation{}, fmt.Errorf("update organisation %s: %w", id, err)
	}
	return out, nil
}

// FindOrganisationByName scans for an organisation with this name
// (case-insensitive). Mock CRM has no name filter, so this is how a create
// becomes "link to the organisation that's already there".
func (c *Client) FindOrganisationByName(ctx context.Context, name string) (RawOrganisation, bool, error) {
	for offset := 0; ; offset += pageSize {
		page, err := listPage[RawOrganisation](ctx, c, "organisations", time.Time{}, pageSize, offset)
		if err != nil {
			return RawOrganisation{}, false, err
		}
		for _, r := range page {
			if strings.EqualFold(r.Name, name) {
				return r, true, nil
			}
		}
		if len(page) < pageSize {
			return RawOrganisation{}, false, nil
		}
	}
}
