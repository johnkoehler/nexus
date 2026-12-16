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
	LeadsWorkflowID = "salesforce/sync_leads"
	LeadsCursorKey  = "mockcrm:leads:salesforce"
)

type LeadSource interface {
	PollLeads(ctx context.Context, since time.Time) ([]mockcrm.RawLead, error)
}

type LeadSink interface {
	UpsertLead(ctx context.Context, lead salesforce.RawLead) error
}

// SyncLeadsWorkflow syncs Leads from Mock CRM into Salesforce Leads.
//
// Known gap: converting a lead in Mock CRM deletes it, and polling can't see
// deletions. The Salesforce lead is left as-is until the webhook workflow
// handles "deleted" events.
type SyncLeadsWorkflow struct {
	Deps
	Source LeadSource
	Sink   LeadSink
}

func (w *SyncLeadsWorkflow) ID() string        { return LeadsWorkflowID }
func (w *SyncLeadsWorkflow) Schema() string    { return schemas.LeadSchemaV1 }
func (w *SyncLeadsWorkflow) CursorKey() string { return LeadsCursorKey }

func (w *SyncLeadsWorkflow) Run(ctx context.Context) error { return w.pipeline().run(ctx) }

func (w *SyncLeadsWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *SyncLeadsWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

func (w *SyncLeadsWorkflow) pipeline() *pipeline[mockcrm.RawLead] {
	return &pipeline[mockcrm.RawLead]{
		Deps:         w.Deps,
		id:           LeadsWorkflowID,
		schema:       schemas.LeadSchemaV1,
		cursorKey:    LeadsCursorKey,
		sourceSystem: mockcrm.SourceSystem,
		poll:         w.Source.PollLeads,
		isRetryable:  mockcrm.IsRetryable,
		rawID:        func(r mockcrm.RawLead) string { return r.ID },
		rawUpdatedAt: mockcrmmap.LeadUpdatedAt,
		mapRaw: func(raw mockcrm.RawLead) (mapped, error) {
			l, err := mockcrmmap.ToLead(raw)
			if err != nil {
				return mapped{}, err
			}
			target := salesforcemap.FromLead(l)
			return mapped{
				canonical:   l,
				fingerprint: l.Fingerprint(),
				target:      target,
				updatedAt:   l.SourceUpdatedAt,
				push:        func(ctx context.Context) error { return w.Sink.UpsertLead(ctx, target) },
			}, nil
		},
	}
}
