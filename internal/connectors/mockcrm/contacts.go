package mockcrm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// RawContact is Mock CRM's Contact shape. Timestamps stay strings here;
// parsing them is the mapper's job. Notes are "<RFC3339 timestamp>|<text>".
type RawContact struct {
	ID              string   `json:"id"`
	Name            string   `json:"name"`
	Email           string   `json:"email"`
	Phone           string   `json:"phone,omitempty"`
	Company         string   `json:"company"`
	OrganisationID  string   `json:"organisationId,omitempty"`
	Notes           []string `json:"notes"`
	LastContactedAt string   `json:"lastContactedAt,omitempty"`
	UpdatedAt       string   `json:"updatedAt"`
}

// GetContact fetches one contact by ID.
func (c *Client) GetContact(ctx context.Context, id string) (RawContact, error) {
	return getOne[RawContact](ctx, c, "contacts", id)
}

// ListContacts fetches one page of contacts updated strictly after since.
func (c *Client) ListContacts(ctx context.Context, since time.Time, limit, offset int) ([]RawContact, error) {
	return listPage[RawContact](ctx, c, "contacts", since, limit, offset)
}

// PollContacts returns every contact updated after since, oldest first.
func (c *Client) PollContacts(ctx context.Context, since time.Time) ([]RawContact, error) {
	return pollAll(ctx, c, "contacts", since, func(r RawContact) (string, string) { return r.UpdatedAt, r.ID })
}

// ContactWrite is the subset of a contact Nexus writes into Mock CRM. Fields
// Nexus doesn't own (company, notes, lastContactedAt) are absent, so an
// update never overwrites them.
type ContactWrite struct {
	Name  string `json:"name"`
	Email string `json:"email"`
	Phone string `json:"phone"`

	// Company and OrganisationID are sent only when set: an empty value
	// means "no information", not "clear it". Mock CRM mirrors the
	// organisation's name into company itself.
	Company        string `json:"company,omitempty"`
	OrganisationID string `json:"organisationId,omitempty"`
}

// CreateContact creates a contact and returns it (with its server-assigned ID).
func (c *Client) CreateContact(ctx context.Context, w ContactWrite) (RawContact, error) {
	var out RawContact
	if err := c.do(ctx, http.MethodPost, "/api/contacts", nil, jsonBody(w), &out); err != nil {
		return RawContact{}, fmt.Errorf("create contact: %w", err)
	}
	return out, nil
}

// UpdateContact applies a partial update to contact id; fields absent from
// ContactWrite keep their value.
func (c *Client) UpdateContact(ctx context.Context, id string, w ContactWrite) (RawContact, error) {
	var out RawContact
	if err := c.do(ctx, http.MethodPatch, "/api/contacts/"+url.PathEscape(id), nil, jsonBody(w), &out); err != nil {
		return RawContact{}, fmt.Errorf("update contact %s: %w", id, err)
	}
	return out, nil
}

// FindContactByEmail scans for a contact with this email (case-insensitive).
// Mock CRM has no email filter and enforces unique emails, so this is how a
// create is turned into "link to the contact that's already there".
func (c *Client) FindContactByEmail(ctx context.Context, email string) (RawContact, bool, error) {
	for offset := 0; ; offset += pageSize {
		page, err := c.ListContacts(ctx, time.Time{}, pageSize, offset)
		if err != nil {
			return RawContact{}, false, err
		}
		for _, r := range page {
			if strings.EqualFold(r.Email, email) {
				return r, true, nil
			}
		}
		if len(page) < pageSize {
			return RawContact{}, false, nil
		}
	}
}

func jsonBody(v any) io.Reader {
	b, _ := json.Marshal(v) // plain structs of strings: cannot fail
	return bytes.NewReader(b)
}
