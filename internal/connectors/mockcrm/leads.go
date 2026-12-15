package mockcrm

import (
	"context"
	"time"
)

// RawLead is Mock CRM's Lead shape. Source is one of Web, Referral, Cold
// Outreach; Status one of New, Contacted, Qualified, Disqualified.
type RawLead struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Company   string `json:"company"`
	Email     string `json:"email"`
	Source    string `json:"source"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

func (c *Client) GetLead(ctx context.Context, id string) (RawLead, error) {
	return getOne[RawLead](ctx, c, "leads", id)
}

// PollLeads returns every lead updated after since, oldest first.
func (c *Client) PollLeads(ctx context.Context, since time.Time) ([]RawLead, error) {
	return pollAll(ctx, c, "leads", since, func(r RawLead) (string, string) { return r.UpdatedAt, r.ID })
}
