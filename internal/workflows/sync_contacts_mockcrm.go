package workflows

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"nexus/internal/connectors/mockcrm"
	"nexus/internal/connectors/salesforce"
	mockcrmmap "nexus/internal/mapping/mockcrm"
	salesforcemap "nexus/internal/mapping/salesforce"
	"nexus/internal/runs"
	"nexus/internal/schemas"
	"nexus/internal/xref"
)

const (
	MockCRMContactsWorkflowID = "mockcrm/sync_contacts"
	MockCRMContactsCursorKey  = "salesforce:contacts:mockcrm"

	salesforceSystem = salesforce.SourceSystem
)

// SalesforceContactSource is the slice of the Salesforce connector this
// workflow polls. *salesforce.Client and *salesforce.FixtureSink implement it.
type SalesforceContactSource interface {
	PollContacts(ctx context.Context, since time.Time) ([]salesforce.RawContact, error)
}

// MockCRMContactSink is the slice of the Mock CRM connector this workflow
// writes through. Mock CRM assigns its own IDs and rejects duplicate emails,
// so "upsert" is update-by-xref, else link-by-email, else create.
type MockCRMContactSink interface {
	CreateContact(ctx context.Context, w mockcrm.ContactWrite) (mockcrm.RawContact, error)
	UpdateContact(ctx context.Context, id string, w mockcrm.ContactWrite) (mockcrm.RawContact, error)
	FindContactByEmail(ctx context.Context, email string) (mockcrm.RawContact, bool, error)
}

// MockCRMContactsWorkflow syncs Contacts from Salesforce into Mock CRM, the
// reverse of salesforce/sync_contacts.
//
// Echo suppression: Salesforce contacts that Nexus itself wrote (they carry
// Nexus_External_Id__c) are skipped, and the contact workflows in the other
// direction skip Mock CRM contacts created from Salesforce (found via the
// xref), so running both directions never ping-pongs a record. Whichever
// system a contact was created in owns it.
type MockCRMContactsWorkflow struct {
	Deps
	Source SalesforceContactSource
	Sink   MockCRMContactSink
	// Orgs, if set, syncs a contact's Account to Mock CRM before the contact
	// and links the contact to the resulting organisation.
	Orgs OrganisationEnsurer
}

// OrganisationEnsurer guarantees a Salesforce Account exists as a Mock CRM
// organisation and returns that organisation's id.
// *MockCRMOrganisationsWorkflow implements it.
type OrganisationEnsurer interface {
	EnsureOrganisation(ctx context.Context, accountID string) (crmOrgID string, err error)
}

func (w *MockCRMContactsWorkflow) ID() string        { return MockCRMContactsWorkflowID }
func (w *MockCRMContactsWorkflow) Schema() string    { return schemas.ContactSchemaV1 }
func (w *MockCRMContactsWorkflow) CursorKey() string { return MockCRMContactsCursorKey }

func (w *MockCRMContactsWorkflow) Run(ctx context.Context) error { return w.pipeline().run(ctx) }

func (w *MockCRMContactsWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *MockCRMContactsWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

func (w *MockCRMContactsWorkflow) pipeline() *pipeline[salesforce.RawContact] {
	return &pipeline[salesforce.RawContact]{
		Deps:         w.Deps,
		id:           MockCRMContactsWorkflowID,
		schema:       schemas.ContactSchemaV1,
		cursorKey:    MockCRMContactsCursorKey,
		sourceSystem: salesforceSystem,
		poll:         w.Source.PollContacts,
		isRetryable:  func(error) bool { return false },
		rawID:        func(r salesforce.RawContact) string { return r.ID },
		rawUpdatedAt: func(r salesforce.RawContact) time.Time { return r.SystemModstamp },
		mapRaw: func(raw salesforce.RawContact) (mapped, error) {
			c, err := salesforcemap.ToContact(raw)
			if err != nil {
				return mapped{}, err
			}
			target := mockcrmmap.FromContact(c)
			var crmOrgID string // resolved in prepare, applied in push
			return mapped{
				canonical:   c,
				fingerprint: c.Fingerprint(),
				target:      target,
				updatedAt:   c.SourceUpdatedAt,
				prepare: func(ctx context.Context) error {
					if raw.NexusExternalID != "" {
						return fmt.Errorf("%w: salesforce contact %s was written by Nexus from mockcrm %s", ErrSkipOrigin, raw.ID, raw.NexusExternalID)
					}
					if c.OrganisationExternalID != "" && w.Orgs != nil {
						id, err := w.Orgs.EnsureOrganisation(ctx, c.OrganisationExternalID)
						if err != nil {
							return err
						}
						crmOrgID = id
					}
					return nil
				},
				push: func(ctx context.Context) error {
					write := target
					write.OrganisationID = crmOrgID
					return w.upsert(ctx, c, write)
				},
			}, nil
		},
	}
}

func (w *MockCRMContactsWorkflow) upsert(ctx context.Context, c schemas.Contact, write mockcrm.ContactWrite) error {
	src := xref.Ref{System: salesforceSystem, ID: c.ExternalID}
	link := func(crmID string) error {
		return w.XRef.Link(ctx, src, xref.Ref{System: mockcrm.SourceSystem, ID: crmID})
	}

	if id, ok, err := w.XRef.Target(ctx, src, mockcrm.SourceSystem); err != nil {
		return err
	} else if ok {
		_, err := w.Sink.UpdateContact(ctx, id, write)
		if !isNotFound(err) {
			return err
		}
		// Deleted in Mock CRM since it was linked: fall through and recreate.
	}

	if existing, found, err := w.Sink.FindContactByEmail(ctx, write.Email); err != nil {
		return err
	} else if found {
		if _, err := w.Sink.UpdateContact(ctx, existing.ID, write); err != nil {
			return err
		}
		return link(existing.ID)
	}

	created, err := w.Sink.CreateContact(ctx, write)
	if err != nil {
		return err
	}
	return link(created.ID)
}

func isNotFound(err error) bool {
	var apiErr *mockcrm.APIError
	return errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound
}

func (w *MockCRMContactsWorkflow) Describe() Definition {
	return Definition{
		Description: "One-way sync of Contacts from Salesforce into Mock CRM, the reverse of salesforce/sync_contacts.",
		Source:      Endpoint{"Salesforce", "SOQL: SELECT ... FROM Contact WHERE SystemModstamp > <cursor>"},
		DependsOn:   []string{MockCRMOrganisationsWorkflowID},
		Target:      Endpoint{"Mock CRM", "PATCH the linked contact, else link by email, else POST /api/contacts"},
		Steps: commonSteps(
			"Query Salesforce contacts modified since the cursor.",
			"Salesforce Contact -> crm.contact.v1 -> Mock CRM contact (first + last joined into name).",
			"Skip (SKIPPED_ORIGIN) contacts Nexus wrote into Salesforce itself, so a record isn't echoed back to where it came from.",
		),
		Notes: []string{
			"Mock CRM assigns its own IDs, so Nexus keeps a cross-reference (salesforce id -> mockcrm id) in nexus.db; resetting Nexus state clears it, and the next sync re-links by email.",
			"A contact whose email already exists in Mock CRM is linked to it and updated rather than duplicated (Mock CRM requires unique emails).",
			"A contact's Account is synced to Mock CRM first (mockcrm/sync_organisations) and the contact is linked to that organisation; its company mirrors the organisation's name. Contacts with no Account keep their Mock CRM organisation and company.",
			"Notes and last-contacted stay Mock CRM's own and are never overwritten.",
			"Ownership follows origin: contacts created in Mock CRM aren't updated from Salesforce, and contacts created from Salesforce aren't pushed back by salesforce/sync_contacts.",
			"Salesforce poll errors aren't classified as retryable yet; a failed cycle just retries on the next poll.",
		},
	}
}
