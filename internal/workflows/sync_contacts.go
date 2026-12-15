// Package workflows orchestrates poll -> validate/map -> push with clear
// step boundaries. Workflows call connectors through narrow interfaces and
// never parse raw vendor JSON directly — that stays in the connector and
// mapping layers.
package workflows

import (
	"context"
	"fmt"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	crmmapping "nexus/internal/mapping/crm"
	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/schemas/crm"
)

const (
	// ContactsWorkflowID identifies this workflow in run records, in
	// idempotency keys, and in the web UI's routes (/workflows/{id}/...).
	ContactsWorkflowID = "sync-contacts"
	ContactsCursorKey  = "mockcrm:contacts"
)

// ContactSource is the slice of the Mock CRM connector this workflow needs.
type ContactSource interface {
	PollContacts(ctx context.Context, since time.Time) ([]mockcrm.RawContact, error)
	GetContact(ctx context.Context, id string) (mockcrm.RawContact, error)
}

// ContactSink is the slice of the Salesforce connector this workflow needs.
type ContactSink interface {
	UpsertContact(ctx context.Context, contact salesforce.RawContact) error
}

// SyncContactsWorkflow syncs Contacts one-directionally from Mock CRM into
// Salesforce: poll for contacts changed since the last cursor, map to
// crm.contact.v1, skip anything whose content was already synced, push, then
// record it as seen and advance the cursor.
type SyncContactsWorkflow struct {
	Deps
	Source ContactSource
	Sink   ContactSink
}

func (w *SyncContactsWorkflow) ID() string        { return ContactsWorkflowID }
func (w *SyncContactsWorkflow) Schema() string    { return crm.ContactSchemaV1 }
func (w *SyncContactsWorkflow) CursorKey() string { return ContactsCursorKey }

func (w *SyncContactsWorkflow) Run(ctx context.Context) error { return w.pipeline().run(ctx) }

func (w *SyncContactsWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *SyncContactsWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

// Replay re-runs a single raw contact, bypassing the ledger and cursor.
func (w *SyncContactsWorkflow) Replay(ctx context.Context, raw mockcrm.RawContact) runs.Record {
	rec, _, _ := w.pipeline().process(ctx, raw, false)
	return rec
}

// EnsureContact makes sure the contact with this Mock CRM ID has been
// synced, fetching and pushing it now if the ledger hasn't seen its current
// content. Deal workflows call it so a deal never reaches Salesforce ahead
// of the contact it belongs to, regardless of poll order.
func (w *SyncContactsWorkflow) EnsureContact(ctx context.Context, id string) error {
	var raw mockcrm.RawContact
	err := platform.Retry(ctx, w.Retry, mockcrm.IsRetryable, func(ctx context.Context) error {
		var getErr error
		raw, getErr = w.Source.GetContact(ctx, id)
		return getErr
	})
	if err != nil {
		return fmt.Errorf("ensure contact %s: %w", id, err)
	}

	rec, _, err := w.pipeline().handle(ctx, raw, time.Time{})
	if err != nil {
		return fmt.Errorf("ensure contact %s: %w", id, err)
	}
	if rec.Status == runs.StatusValidationFailed || rec.Status == runs.StatusTargetError {
		return fmt.Errorf("ensure contact %s: %s: %s", id, rec.Status, rec.Error)
	}
	return nil
}

func (w *SyncContactsWorkflow) pipeline() *pipeline[mockcrm.RawContact] {
	return &pipeline[mockcrm.RawContact]{
		Deps:         w.Deps,
		id:           ContactsWorkflowID,
		schema:       crm.ContactSchemaV1,
		cursorKey:    ContactsCursorKey,
		sourceSystem: mockcrm.SourceSystem,
		poll:         w.Source.PollContacts,
		isRetryable:  mockcrm.IsRetryable,
		rawID:        func(r mockcrm.RawContact) string { return r.ID },
		rawUpdatedAt: crmmapping.MockCRMUpdatedAt,
		mapRaw: func(raw mockcrm.RawContact) (mapped, error) {
			c, err := crmmapping.FromMockCRMContact(raw)
			if err != nil {
				return mapped{}, err
			}
			target := crmmapping.ToSalesforce(c)
			return mapped{
				canonical:   c,
				fingerprint: c.Fingerprint(),
				target:      target,
				updatedAt:   c.SourceUpdatedAt,
				push:        func(ctx context.Context) error { return w.Sink.UpsertContact(ctx, target) },
			}, nil
		},
	}
}
