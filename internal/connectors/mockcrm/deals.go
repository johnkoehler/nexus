package mockcrm

import (
	"context"
	"time"
)

// RawDeal is Mock CRM's Deal shape. ContactID is a hard foreign key: Mock
// CRM rejects a deal whose contact doesn't exist. ExpectedCloseDate is a
// plain YYYY-MM-DD date.
type RawDeal struct {
	ID                string  `json:"id"`
	Title             string  `json:"title"`
	Value             float64 `json:"value"`
	Stage             string  `json:"stage"`
	ContactID         string  `json:"contactId"`
	Owner             string  `json:"owner"`
	ExpectedCloseDate string  `json:"expectedCloseDate"`
	UpdatedAt         string  `json:"updatedAt"`
}

func (c *Client) GetDeal(ctx context.Context, id string) (RawDeal, error) {
	return getOne[RawDeal](ctx, c, "deals", id)
}

// PollDeals returns every deal updated after since, oldest first.
func (c *Client) PollDeals(ctx context.Context, since time.Time) ([]RawDeal, error) {
	return pollAll(ctx, c, "deals", since, func(r RawDeal) (string, string) { return r.UpdatedAt, r.ID })
}
