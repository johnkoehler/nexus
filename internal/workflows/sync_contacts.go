// Package workflows orchestrates poll -> validate/map -> push with clear
// step boundaries. Workflows call connectors through narrow interfaces and
// never parse raw vendor JSON directly — that stays in the connector and
// mapping layers.
package workflows

import (
	"context"
	"errors"
	"fmt"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	"nexus/internal/connectors/sapling"
	mockcrmmap "nexus/internal/mapping/mockcrm"
	salesforcemap "nexus/internal/mapping/salesforce"
	saplingmap "nexus/internal/mapping/sapling"
	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/schemas"
	"nexus/internal/xref"
)

const (
	// Workflow IDs are "<target system>/<flow>". They identify a workflow in
	// run records, idempotency keys, auto-poll settings and the web UI's
	// routes (/workflows/{id}/...). Each workflow owns its own cursor, so
	// the three contact workflows progress independently over the same source.
	SalesforceContactsWorkflowID = "salesforce/sync_contacts"
	SalesforceContactsCursorKey  = "mockcrm:contacts:salesforce"

	ERPContactsWorkflowID = "sapling/sync_contacts"
	ERPContactsCursorKey  = "mockcrm:contacts:sapling"

	// FanoutContactsWorkflowID polls Mock CRM once and writes each contact
	// to every target.
	FanoutContactsWorkflowID = "fanout/sync_contacts"
	FanoutContactsCursorKey  = "mockcrm:contacts:fanout"
)

// ContactSource is the slice of the Mock CRM connector these workflows need.
type ContactSource interface {
	PollContacts(ctx context.Context, since time.Time) ([]mockcrm.RawContact, error)
	GetContact(ctx context.Context, id string) (mockcrm.RawContact, error)
}

// ContactSink is the slice of the Salesforce connector these workflows need.
type ContactSink interface {
	UpsertContact(ctx context.Context, contact salesforce.RawContact) error
}

// CustomerSink is the slice of the SAPling connector these workflows need.
type CustomerSink interface {
	UpsertCustomer(ctx context.Context, customer sapling.RawCustomer) error
}

// contactTarget turns a canonical contact into what a workflow will write
// (shown in the UI) and the call that writes it.
type contactTarget func(c schemas.Contact) (target any, push func(ctx context.Context) error)

// contactsPipeline is the Mock CRM contact poll -> contact.v1 -> target
// pipeline shared by every contact workflow; they differ only in identity,
// cursor and target.
func contactsPipeline(d Deps, id, cursorKey string, src ContactSource, to contactTarget) *pipeline[mockcrm.RawContact] {
	return &pipeline[mockcrm.RawContact]{
		Deps:         d,
		id:           id,
		schema:       schemas.ContactSchemaV1,
		cursorKey:    cursorKey,
		sourceSystem: mockcrm.SourceSystem,
		poll:         src.PollContacts,
		isRetryable:  mockcrm.IsRetryable,
		rawID:        func(r mockcrm.RawContact) string { return r.ID },
		rawUpdatedAt: mockcrmmap.ContactUpdatedAt,
		mapRaw: func(raw mockcrm.RawContact) (mapped, error) {
			c, err := mockcrmmap.ToContact(raw)
			if err != nil {
				return mapped{}, err
			}
			target, push := to(c)
			return mapped{
				canonical:   c,
				fingerprint: c.Fingerprint(),
				target:      target,
				updatedAt:   c.SourceUpdatedAt,
				push:        push,
			}, nil
		},
	}
}

// createdFromSalesforce reports whether Mock CRM contact crmID was created by
// mockcrm/sync_contacts from a Salesforce contact. Pushing it back would
// create a duplicate there, so the Salesforce-bound writes skip it.
func (d Deps) createdFromSalesforce(ctx context.Context, crmID string) (bool, error) {
	if d.XRef == nil {
		return false, nil
	}
	_, ok, err := d.XRef.Origin(ctx, xref.Ref{System: mockcrm.SourceSystem, ID: crmID}, salesforceSystem)
	return ok, err
}

func skipEcho(c schemas.Contact) error {
	return fmt.Errorf("%w: mockcrm contact %s was created from a salesforce contact", ErrSkipOrigin, c.ExternalID)
}

// AccountEnsurer guarantees a Mock CRM organisation exists as a Salesforce
// Account. *SalesforceOrganisationsWorkflow implements it.
type AccountEnsurer interface {
	EnsureOrganisation(ctx context.Context, crmOrgID string) error
}

// salesforceContactPush is the Salesforce-bound write shared by
// salesforce/sync_contacts and the fanout workflow: skip echoes, make sure
// the contact's Account exists, point the contact at it, upsert.
type salesforceContactPush struct {
	deps     Deps
	accounts AccountEnsurer // optional: nil leaves contacts unlinked
	sink     ContactSink
}

// push reports skipped=true when the contact was created from Salesforce.
func (p salesforceContactPush) push(ctx context.Context, c schemas.Contact, t salesforce.RawContact) (skipped bool, err error) {
	if echo, err := p.deps.createdFromSalesforce(ctx, c.ExternalID); err != nil || echo {
		return echo, err
	}
	if c.OrganisationExternalID != "" {
		// An organisation created from a Salesforce Account is referenced by
		// that Account's Id; any other is ensured as an Account first and
		// referenced by its Nexus external id.
		if sfID, fromSF, err := originAccount(ctx, p.deps.XRef, c.OrganisationExternalID); err != nil {
			return false, err
		} else if fromSF {
			t.AccountID, t.AccountExternalID = sfID, ""
		} else if p.accounts != nil {
			if err := p.accounts.EnsureOrganisation(ctx, c.OrganisationExternalID); err != nil {
				return false, err
			}
		} else {
			t.AccountExternalID = ""
		}
	}
	return false, p.sink.UpsertContact(ctx, t)
}

// SalesforceContactsWorkflow syncs Contacts one-directionally from Mock CRM
// into Salesforce: poll for contacts changed since the last cursor, map to
// contact.v1, skip anything whose content was already synced, push, then
// record it as seen and advance the cursor.
type SalesforceContactsWorkflow struct {
	Deps
	Source ContactSource
	Sink   ContactSink
	// Accounts, if set, syncs a contact's organisation to Salesforce before
	// the contact and links the two.
	Accounts AccountEnsurer
}

func (w *SalesforceContactsWorkflow) ID() string        { return SalesforceContactsWorkflowID }
func (w *SalesforceContactsWorkflow) Schema() string    { return schemas.ContactSchemaV1 }
func (w *SalesforceContactsWorkflow) CursorKey() string { return SalesforceContactsCursorKey }

func (w *SalesforceContactsWorkflow) Run(ctx context.Context) error { return w.pipeline().run(ctx) }

func (w *SalesforceContactsWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *SalesforceContactsWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

// Replay re-runs a single raw contact, bypassing the ledger and cursor.
func (w *SalesforceContactsWorkflow) Replay(ctx context.Context, raw mockcrm.RawContact) runs.Record {
	rec, _, _ := w.pipeline().process(ctx, raw, false)
	return rec
}

// EnsureContact makes sure the contact with this Mock CRM ID has been
// synced, fetching and pushing it now if the ledger hasn't seen its current
// content. Deal workflows call it so a deal never reaches Salesforce ahead
// of the contact it belongs to, regardless of poll order.
func (w *SalesforceContactsWorkflow) EnsureContact(ctx context.Context, id string) error {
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

func (w *SalesforceContactsWorkflow) pipeline() *pipeline[mockcrm.RawContact] {
	return contactsPipeline(w.Deps, SalesforceContactsWorkflowID, SalesforceContactsCursorKey, w.Source, w.target)
}

func (w *SalesforceContactsWorkflow) target(c schemas.Contact) (any, func(context.Context) error) {
	t := salesforcemap.FromContact(c)
	return t, func(ctx context.Context) error {
		skipped, err := salesforceContactPush{w.Deps, w.Accounts, w.Sink}.push(ctx, c, t)
		if skipped {
			return skipEcho(c)
		}
		return err
	}
}

// ERPContactsWorkflow syncs Contacts one-directionally from Mock CRM into the
// SAPling as Customers.
type ERPContactsWorkflow struct {
	Deps
	Source ContactSource
	Sink   CustomerSink
}

func (w *ERPContactsWorkflow) ID() string        { return ERPContactsWorkflowID }
func (w *ERPContactsWorkflow) Schema() string    { return schemas.ContactSchemaV1 }
func (w *ERPContactsWorkflow) CursorKey() string { return ERPContactsCursorKey }

func (w *ERPContactsWorkflow) Run(ctx context.Context) error { return w.pipeline().run(ctx) }

func (w *ERPContactsWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *ERPContactsWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

func (w *ERPContactsWorkflow) pipeline() *pipeline[mockcrm.RawContact] {
	return contactsPipeline(w.Deps, ERPContactsWorkflowID, ERPContactsCursorKey, w.Source, w.target)
}

func (w *ERPContactsWorkflow) target(c schemas.Contact) (any, func(context.Context) error) {
	t := saplingmap.FromContact(c)
	return t, func(ctx context.Context) error { return w.Sink.UpsertCustomer(ctx, t) }
}

// FanoutContactsWorkflow polls Mock CRM contacts once, maps each to
// contact.v1 once, and writes it to both Salesforce and the SAPling.
// One cursor and one run record per contact.
//
// Both targets are always attempted; if either fails the record is a
// TARGET_ERROR, the cursor freezes, and the next cycle retries both. That is
// safe because each target's write is an idempotent upsert, at the cost of
// re-sending to the target that had already succeeded.
type FanoutContactsWorkflow struct {
	Deps
	Source     ContactSource
	Salesforce ContactSink
	ERP        CustomerSink
	// Accounts, if set, syncs a contact's organisation to Salesforce first.
	Accounts AccountEnsurer
}

func (w *FanoutContactsWorkflow) ID() string        { return FanoutContactsWorkflowID }
func (w *FanoutContactsWorkflow) Schema() string    { return schemas.ContactSchemaV1 }
func (w *FanoutContactsWorkflow) CursorKey() string { return FanoutContactsCursorKey }

func (w *FanoutContactsWorkflow) Run(ctx context.Context) error { return w.pipeline().run(ctx) }

func (w *FanoutContactsWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *FanoutContactsWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

// fanoutTarget is what the fanout workflow writes, one entry per target.
type fanoutTarget struct {
	Salesforce salesforce.RawContact `json:"salesforce"`
	SAPling    sapling.RawCustomer   `json:"sapling"`
}

func (w *FanoutContactsWorkflow) pipeline() *pipeline[mockcrm.RawContact] {
	return contactsPipeline(w.Deps, FanoutContactsWorkflowID, FanoutContactsCursorKey, w.Source, func(c schemas.Contact) (any, func(context.Context) error) {
		t := fanoutTarget{Salesforce: salesforcemap.FromContact(c), SAPling: saplingmap.FromContact(c)}
		return t, func(ctx context.Context) error {
			var errs []error
			// A contact created from Salesforce still goes to the ERP, just not back to Salesforce.
			if _, err := (salesforceContactPush{w.Deps, w.Accounts, w.Salesforce}).push(ctx, c, t.Salesforce); err != nil {
				errs = append(errs, fmt.Errorf("salesforce: %w", err))
			}
			if err := w.ERP.UpsertCustomer(ctx, t.SAPling); err != nil {
				errs = append(errs, fmt.Errorf("sapling: %w", err))
			}
			return errors.Join(errs...)
		}
	})
}
