package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"nexus/internal/composer"
	connector "nexus/internal/connectors/salesforce"
	mapping "nexus/internal/mapping/salesforce"
	"nexus/internal/schemas"
)

// SalesforceContact is the port type of a Salesforce Contact write.
const SalesforceContact composer.PortType = "salesforce.contact"

// SalesforceContactFromCanonical maps contact.v1 to a Salesforce Contact.
type SalesforceContactFromCanonical struct{}

func (SalesforceContactFromCanonical) Spec() composer.Spec {
	return composer.Spec{Name: "salesforce.contact.from_canonical", Kind: composer.KindMapper, In: ContactV1, Out: SalesforceContact}
}

func (SalesforceContactFromCanonical) Map(in composer.Envelope) (composer.Envelope, error) {
	var c schemas.Contact
	if err := json.Unmarshal(in.Payload, &c); err != nil {
		return composer.Envelope{}, fmt.Errorf("decode contact.v1: %w", err)
	}
	return encode(in, in.UpdatedAt, mapping.FromContact(c))
}

// ContactUpserter is the slice of the Salesforce client the target needs.
type ContactUpserter interface {
	UpsertContact(ctx context.Context, contact connector.RawContact) error
}

// SalesforceContactTarget upserts a Contact on Nexus_External_Id__c.
type SalesforceContactTarget struct{ Client ContactUpserter }

func (SalesforceContactTarget) Spec() composer.Spec {
	return composer.Spec{Name: "salesforce.contact.target", Kind: composer.KindTarget, System: connector.SourceSystem, In: SalesforceContact}
}

func (t SalesforceContactTarget) Push(ctx context.Context, in composer.Envelope) error {
	var raw connector.RawContact
	if err := json.Unmarshal(in.Payload, &raw); err != nil {
		return fmt.Errorf("decode salesforce contact: %w", err)
	}
	return t.Client.UpsertContact(ctx, raw)
}

// SalesforceContact is also the port type of a polled Salesforce Contact: it is
// the record's own shape, so the source emits it and from_canonical's output
// matches it.
//
// A Salesforce contact is a different thing from a Salesforce contact *write*,
// but they share RawContact, so one port type serves both.

// SalesforceContactPoller is the slice of the Salesforce client the source needs.
type SalesforceContactPoller interface {
	PollContacts(ctx context.Context, since time.Time) ([]connector.RawContact, error)
}

// SalesforceContactsSource polls Salesforce contacts (SOQL on SystemModstamp).
type SalesforceContactsSource struct{ Client SalesforceContactPoller }

func (SalesforceContactsSource) Spec() composer.Spec {
	return composer.Spec{Name: "salesforce.contacts.source", Kind: composer.KindSource, System: connector.SourceSystem, Out: SalesforceContact, Sample: sampleSalesforceContact}
}

func (s SalesforceContactsSource) Poll(ctx context.Context, since time.Time) ([]composer.Envelope, error) {
	raws, err := s.Client.PollContacts(ctx, since)
	if err != nil {
		return nil, err
	}
	out := make([]composer.Envelope, 0, len(raws))
	for _, r := range raws {
		env, err := salesforceEnvelope(r)
		if err != nil {
			return nil, err
		}
		out = append(out, env)
	}
	return out, nil
}

// Retryable is false: Salesforce poll errors aren't classified yet, so a
// failed cycle just retries on the next poll (as in mockcrm/sync_contacts).
func (SalesforceContactsSource) Retryable(error) bool { return false }

func (SalesforceContactsSource) Decode(payload []byte) (composer.Envelope, error) {
	var raw connector.RawContact
	if err := json.Unmarshal(payload, &raw); err != nil {
		return composer.Envelope{}, fmt.Errorf("decode salesforce contact: %w", err)
	}
	return salesforceEnvelope(raw)
}

func salesforceEnvelope(raw connector.RawContact) (composer.Envelope, error) {
	payload, err := json.Marshal(raw)
	if err != nil {
		return composer.Envelope{}, fmt.Errorf("encode salesforce contact %s: %w", raw.ID, err)
	}
	return composer.Envelope{ID: raw.ID, System: connector.SourceSystem, UpdatedAt: raw.SystemModstamp, Payload: payload}, nil
}

// SalesforceContactToCanonical maps a Salesforce contact to contact.v1. A
// contact Nexus itself wrote (it carries Nexus_External_Id__c) maps normally
// but is flagged with composer.ErrSkipOrigin so it is not written back to the
// system it came from.
type SalesforceContactToCanonical struct{}

func (SalesforceContactToCanonical) Spec() composer.Spec {
	return composer.Spec{Name: "salesforce.contact.to_canonical", Kind: composer.KindMapper, In: SalesforceContact, Out: ContactV1}
}

func (SalesforceContactToCanonical) Map(in composer.Envelope) (composer.Envelope, error) {
	var raw connector.RawContact
	if err := json.Unmarshal(in.Payload, &raw); err != nil {
		return composer.Envelope{}, fmt.Errorf("decode salesforce contact: %w", err)
	}
	c, err := mapping.ToContact(raw)
	if err != nil {
		return composer.Envelope{}, err
	}
	out, err := encode(in, c.SourceUpdatedAt, c)
	if err != nil {
		return composer.Envelope{}, err
	}
	if raw.NexusExternalID != "" {
		return out, fmt.Errorf("%w: salesforce contact %s was written by Nexus from mockcrm %s", composer.ErrSkipOrigin, raw.ID, raw.NexusExternalID)
	}
	return out, nil
}

// Fingerprint implements composer.Fingerprinter.
func (SalesforceContactToCanonical) Fingerprint(canonical json.RawMessage) (any, error) {
	var c schemas.Contact
	if err := json.Unmarshal(canonical, &c); err != nil {
		return nil, fmt.Errorf("decode contact.v1: %w", err)
	}
	return c.Fingerprint(), nil
}

const sampleSalesforceContact = `{
  "Id": "003SAMPLE01",
  "FirstName": "Grace",
  "LastName": "Hopper",
  "Email": "grace@example.com",
  "Phone": "555-0111",
  "AccountId": "001SAMPLE01",
  "AccountName": "Navy Research",
  "SystemModstamp": "2026-12-14T08:00:00Z"
}`
