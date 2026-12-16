package workflows

import (
	"context"
	"fmt"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	mockcrmmap "nexus/internal/mapping/mockcrm"
	salesforcemap "nexus/internal/mapping/salesforce"
	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/schemas"
	"nexus/internal/xref"
)

const (
	SalesforceOrganisationsWorkflowID = "salesforce/sync_organisations"
	SalesforceOrganisationsCursorKey  = "mockcrm:organisations:salesforce"

	MockCRMOrganisationsWorkflowID = "mockcrm/sync_organisations"
	MockCRMOrganisationsCursorKey  = "salesforce:organisations:mockcrm"
)

// OrganisationSource is the slice of the Mock CRM connector the
// organisation workflow reads.
type OrganisationSource interface {
	PollOrganisations(ctx context.Context, since time.Time) ([]mockcrm.RawOrganisation, error)
	GetOrganisation(ctx context.Context, id string) (mockcrm.RawOrganisation, error)
}

// AccountSink is the slice of the Salesforce connector that writes Accounts.
type AccountSink interface {
	UpsertAccount(ctx context.Context, account salesforce.RawAccount) error
}

// AccountSource is the slice of the Salesforce connector that reads Accounts.
type AccountSource interface {
	PollAccounts(ctx context.Context, since time.Time) ([]salesforce.RawAccount, error)
	GetAccount(ctx context.Context, id string) (salesforce.RawAccount, error)
}

// OrganisationSink is the slice of the Mock CRM connector that writes
// organisations. Mock CRM assigns its own IDs, so "upsert" is update-by-xref,
// else link-by-name, else create.
type OrganisationSink interface {
	CreateOrganisation(ctx context.Context, w mockcrm.OrganisationWrite) (mockcrm.RawOrganisation, error)
	UpdateOrganisation(ctx context.Context, id string, w mockcrm.OrganisationWrite) (mockcrm.RawOrganisation, error)
	FindOrganisationByName(ctx context.Context, name string) (mockcrm.RawOrganisation, bool, error)
}

// ---- Mock CRM organisations -> Salesforce Accounts ----

// SalesforceOrganisationsWorkflow syncs organisations from Mock CRM into
// Salesforce Accounts (keyed by Nexus_External_Id__c). Organisations that
// mockcrm/sync_organisations created from a Salesforce Account are skipped,
// so an Account is never echoed back as a duplicate.
type SalesforceOrganisationsWorkflow struct {
	Deps
	Source OrganisationSource
	Sink   AccountSink
}

func (w *SalesforceOrganisationsWorkflow) ID() string { return SalesforceOrganisationsWorkflowID }
func (w *SalesforceOrganisationsWorkflow) Schema() string {
	return schemas.OrganisationSchemaV1
}
func (w *SalesforceOrganisationsWorkflow) CursorKey() string { return SalesforceOrganisationsCursorKey }

func (w *SalesforceOrganisationsWorkflow) Run(ctx context.Context) error {
	return w.pipeline().run(ctx)
}

func (w *SalesforceOrganisationsWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *SalesforceOrganisationsWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

// EnsureOrganisation makes sure the Mock CRM organisation has been synced,
// fetching and pushing it now if the ledger hasn't seen its current content.
// Contact workflows call it so a contact never reaches Salesforce ahead of
// its Account.
func (w *SalesforceOrganisationsWorkflow) EnsureOrganisation(ctx context.Context, id string) error {
	var raw mockcrm.RawOrganisation
	err := platform.Retry(ctx, w.Retry, mockcrm.IsRetryable, func(ctx context.Context) error {
		var getErr error
		raw, getErr = w.Source.GetOrganisation(ctx, id)
		return getErr
	})
	if err != nil {
		return fmt.Errorf("ensure organisation %s: %w", id, err)
	}
	rec, _, err := w.pipeline().handle(ctx, raw, time.Time{})
	if err != nil {
		return fmt.Errorf("ensure organisation %s: %w", id, err)
	}
	if rec.Status == runs.StatusValidationFailed || rec.Status == runs.StatusTargetError {
		return fmt.Errorf("ensure organisation %s: %s: %s", id, rec.Status, rec.Error)
	}
	return nil
}

func (w *SalesforceOrganisationsWorkflow) pipeline() *pipeline[mockcrm.RawOrganisation] {
	return &pipeline[mockcrm.RawOrganisation]{
		Deps:         w.Deps,
		id:           SalesforceOrganisationsWorkflowID,
		schema:       schemas.OrganisationSchemaV1,
		cursorKey:    SalesforceOrganisationsCursorKey,
		sourceSystem: mockcrm.SourceSystem,
		poll:         w.Source.PollOrganisations,
		isRetryable:  mockcrm.IsRetryable,
		rawID:        func(r mockcrm.RawOrganisation) string { return r.ID },
		rawUpdatedAt: mockcrmmap.OrganisationUpdatedAt,
		mapRaw: func(raw mockcrm.RawOrganisation) (mapped, error) {
			o, err := mockcrmmap.ToOrganisation(raw)
			if err != nil {
				return mapped{}, err
			}
			target := salesforcemap.FromOrganisation(o)
			return mapped{
				canonical:   o,
				fingerprint: o.Fingerprint(),
				target:      target,
				updatedAt:   o.SourceUpdatedAt,
				prepare: func(ctx context.Context) error {
					if _, ok, err := w.originAccount(ctx, o.ExternalID); err != nil {
						return err
					} else if ok {
						return fmt.Errorf("%w: mockcrm organisation %s was created from a salesforce account", ErrSkipOrigin, o.ExternalID)
					}
					return nil
				},
				push: func(ctx context.Context) error { return w.Sink.UpsertAccount(ctx, target) },
			}, nil
		},
	}
}

func (w *SalesforceOrganisationsWorkflow) originAccount(ctx context.Context, crmOrgID string) (string, bool, error) {
	return originAccount(ctx, w.XRef, crmOrgID)
}

// originAccount returns the Salesforce Account Id a Mock CRM organisation was
// created from, if it was created from one.
func originAccount(ctx context.Context, x xref.Store, crmOrgID string) (string, bool, error) {
	if x == nil {
		return "", false, nil
	}
	return x.Origin(ctx, xref.Ref{System: mockcrm.SourceSystem, ID: crmOrgID}, salesforceSystem)
}

func (w *SalesforceOrganisationsWorkflow) Describe() Definition {
	return Definition{
		Description: "One-way sync of organisations from Mock CRM into Salesforce Accounts.",
		Source:      Endpoint{"Mock CRM", "GET /api/organisations?updated_since=<cursor>"},
		Target:      Endpoint{"Salesforce", "Upsert Account (by Nexus_External_Id__c)"},
		Steps: commonSteps(
			"Fetch organisations changed since the cursor, paginated; transient errors are retried with backoff.",
			"Mock CRM organisation -> organisation.v1 -> Salesforce Account.",
			"Skip (SKIPPED_ORIGIN) organisations that were created from a Salesforce Account, so they aren't echoed back as duplicates.",
		),
		Notes: []string{
			"Needs a Nexus_External_Id__c External ID field on Account in the Salesforce org (the contact sync already needs it on Contact).",
			"Also exposes EnsureOrganisation, used by the contact workflows to guarantee an Account exists before its contacts are pushed.",
		},
	}
}

// ---- Salesforce Accounts -> Mock CRM organisations ----

// MockCRMOrganisationsWorkflow syncs Salesforce Accounts into Mock CRM
// organisations, the reverse of salesforce/sync_organisations. Accounts that
// Nexus itself wrote into Salesforce (they carry Nexus_External_Id__c) are
// skipped. An Account whose name matches an existing organisation is linked
// to it rather than duplicated.
type MockCRMOrganisationsWorkflow struct {
	Deps
	Source AccountSource
	Sink   OrganisationSink
}

func (w *MockCRMOrganisationsWorkflow) ID() string        { return MockCRMOrganisationsWorkflowID }
func (w *MockCRMOrganisationsWorkflow) Schema() string    { return schemas.OrganisationSchemaV1 }
func (w *MockCRMOrganisationsWorkflow) CursorKey() string { return MockCRMOrganisationsCursorKey }

func (w *MockCRMOrganisationsWorkflow) Run(ctx context.Context) error { return w.pipeline().run(ctx) }

func (w *MockCRMOrganisationsWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *MockCRMOrganisationsWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

// EnsureOrganisation makes sure the Salesforce Account has been synced and
// returns the Mock CRM organisation id it corresponds to. An Account that
// Nexus created from a Mock CRM organisation resolves to that organisation.
func (w *MockCRMOrganisationsWorkflow) EnsureOrganisation(ctx context.Context, accountID string) (string, error) {
	src := xref.Ref{System: salesforceSystem, ID: accountID}
	raw, err := w.Source.GetAccount(ctx, accountID)
	if err != nil {
		return "", fmt.Errorf("ensure account %s: %w", accountID, err)
	}
	if raw.NexusExternalID != "" {
		return raw.NexusExternalID, nil // created by Nexus from this Mock CRM organisation
	}
	rec, _, err := w.pipeline().handle(ctx, raw, time.Time{})
	if err != nil {
		return "", fmt.Errorf("ensure account %s: %w", accountID, err)
	}
	if rec.Status == runs.StatusValidationFailed || rec.Status == runs.StatusTargetError {
		return "", fmt.Errorf("ensure account %s: %s: %s", accountID, rec.Status, rec.Error)
	}
	id, ok, err := w.XRef.Target(ctx, src, mockcrm.SourceSystem)
	if err != nil {
		return "", err
	}
	if !ok {
		return "", fmt.Errorf("ensure account %s: not linked to a mock crm organisation after sync", accountID)
	}
	return id, nil
}

func (w *MockCRMOrganisationsWorkflow) pipeline() *pipeline[salesforce.RawAccount] {
	return &pipeline[salesforce.RawAccount]{
		Deps:         w.Deps,
		id:           MockCRMOrganisationsWorkflowID,
		schema:       schemas.OrganisationSchemaV1,
		cursorKey:    MockCRMOrganisationsCursorKey,
		sourceSystem: salesforceSystem,
		poll:         w.Source.PollAccounts,
		isRetryable:  func(error) bool { return false },
		rawID:        func(r salesforce.RawAccount) string { return r.ID },
		rawUpdatedAt: func(r salesforce.RawAccount) time.Time { return r.SystemModstamp },
		mapRaw: func(raw salesforce.RawAccount) (mapped, error) {
			o, err := salesforcemap.ToOrganisation(raw)
			if err != nil {
				return mapped{}, err
			}
			target := mockcrmmap.FromOrganisation(o)
			return mapped{
				canonical:   o,
				fingerprint: o.Fingerprint(),
				target:      target,
				updatedAt:   o.SourceUpdatedAt,
				prepare: func(context.Context) error {
					if raw.NexusExternalID != "" {
						return fmt.Errorf("%w: salesforce account %s was written by Nexus from mockcrm %s", ErrSkipOrigin, raw.ID, raw.NexusExternalID)
					}
					return nil
				},
				push: func(ctx context.Context) error { return w.upsert(ctx, o.ExternalID, target) },
			}, nil
		},
	}
}

func (w *MockCRMOrganisationsWorkflow) upsert(ctx context.Context, accountID string, write mockcrm.OrganisationWrite) error {
	src := xref.Ref{System: salesforceSystem, ID: accountID}
	link := func(crmID string) error {
		return w.XRef.Link(ctx, src, xref.Ref{System: mockcrm.SourceSystem, ID: crmID})
	}

	if id, ok, err := w.XRef.Target(ctx, src, mockcrm.SourceSystem); err != nil {
		return err
	} else if ok {
		_, err := w.Sink.UpdateOrganisation(ctx, id, write)
		if !isNotFound(err) {
			return err
		}
		// Deleted in Mock CRM since it was linked: fall through and recreate.
	}
	if existing, found, err := w.Sink.FindOrganisationByName(ctx, write.Name); err != nil {
		return err
	} else if found {
		if _, err := w.Sink.UpdateOrganisation(ctx, existing.ID, write); err != nil {
			return err
		}
		return link(existing.ID)
	}
	created, err := w.Sink.CreateOrganisation(ctx, write)
	if err != nil {
		return err
	}
	return link(created.ID)
}

func (w *MockCRMOrganisationsWorkflow) Describe() Definition {
	return Definition{
		Description: "One-way sync of Salesforce Accounts into Mock CRM organisations, the reverse of salesforce/sync_organisations.",
		Source:      Endpoint{"Salesforce", "SOQL: SELECT ... FROM Account WHERE SystemModstamp > <cursor>"},
		Target:      Endpoint{"Mock CRM", "PATCH the linked organisation, else link by name, else POST /api/organisations"},
		Steps: commonSteps(
			"Query Salesforce Accounts modified since the cursor.",
			"Salesforce Account -> organisation.v1 -> Mock CRM organisation.",
			"Skip (SKIPPED_ORIGIN) Accounts that Nexus wrote into Salesforce itself, so an organisation isn't echoed back to where it came from.",
		),
		Notes: []string{
			"Mock CRM assigns its own IDs, so Nexus keeps a cross-reference (salesforce account id -> mockcrm organisation id) in nexus.db.",
			"An Account whose name matches an existing Mock CRM organisation (case-insensitive) is linked to it and updated rather than duplicated.",
			"Also exposes EnsureOrganisation, used by mockcrm/sync_contacts to guarantee an organisation exists before its contacts are pushed.",
		},
	}
}
