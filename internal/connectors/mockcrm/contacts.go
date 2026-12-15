package mockcrm

import (
	"context"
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
