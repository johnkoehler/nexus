package workflows

import (
	"context"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	mockcrmmap "nexus/internal/mapping/mockcrm"
	salesforcemap "nexus/internal/mapping/salesforce"
	"nexus/internal/runs"
	"nexus/internal/schemas"
)

const (
	DealsWorkflowID = "salesforce/sync_deals"
	DealsCursorKey  = "mockcrm:deals:salesforce"
)

type DealSource interface {
	PollDeals(ctx context.Context, since time.Time) ([]mockcrm.RawDeal, error)
}

type DealSink interface {
	UpsertOpportunity(ctx context.Context, opp salesforce.RawOpportunity) error
}

// ContactEnsurer guarantees a contact has been synced to the target.
// *SalesforceContactsWorkflow implements it.
type ContactEnsurer interface {
	EnsureContact(ctx context.Context, id string) error
}

// SyncDealsWorkflow syncs Deals from Mock CRM into Salesforce Opportunities.
// Referential ordering: before a deal is pushed, its contact is ensured
// (fetched and synced if the ledger hasn't seen it), so out-of-order
// updates — a deal changing before its contact has been polled — never
// reference a contact the target doesn't have.
type SyncDealsWorkflow struct {
	Deps
	Source   DealSource
	Sink     DealSink
	Contacts ContactEnsurer
}

func (w *SyncDealsWorkflow) ID() string        { return DealsWorkflowID }
func (w *SyncDealsWorkflow) Schema() string    { return schemas.DealSchemaV1 }
func (w *SyncDealsWorkflow) CursorKey() string { return DealsCursorKey }

func (w *SyncDealsWorkflow) Run(ctx context.Context) error { return w.pipeline().run(ctx) }

func (w *SyncDealsWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *SyncDealsWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

func (w *SyncDealsWorkflow) pipeline() *pipeline[mockcrm.RawDeal] {
	return &pipeline[mockcrm.RawDeal]{
		Deps:         w.Deps,
		id:           DealsWorkflowID,
		schema:       schemas.DealSchemaV1,
		cursorKey:    DealsCursorKey,
		sourceSystem: mockcrm.SourceSystem,
		poll:         w.Source.PollDeals,
		isRetryable:  mockcrm.IsRetryable,
		rawID:        func(r mockcrm.RawDeal) string { return r.ID },
		rawUpdatedAt: mockcrmmap.DealUpdatedAt,
		mapRaw: func(raw mockcrm.RawDeal) (mapped, error) {
			d, err := mockcrmmap.ToDeal(raw)
			if err != nil {
				return mapped{}, err
			}
			target := salesforcemap.FromDeal(d)
			return mapped{
				canonical:   d,
				fingerprint: d.Fingerprint(),
				target:      target,
				updatedAt:   d.SourceUpdatedAt,
				prepare:     func(ctx context.Context) error { return w.Contacts.EnsureContact(ctx, d.ContactExternalID) },
				push:        func(ctx context.Context) error { return w.Sink.UpsertOpportunity(ctx, target) },
			}, nil
		},
	}
}
