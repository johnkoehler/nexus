// Package blocks adapts existing connectors and mappers into composer
// blocks. Adapters hold no logic of their own: each decodes the envelope
// payload into the connector's or schema's typed struct and delegates.
package blocks

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"nexus/internal/composer"
	connector "nexus/internal/connectors/mockcrm"
	mapping "nexus/internal/mapping/mockcrm"
	"nexus/internal/schemas"
)

// Port types for Mock CRM contacts.
const (
	MockCRMContact composer.PortType = "mockcrm.contact"
	ContactV1      composer.PortType = schemas.ContactSchemaV1
)

// ContactPoller is the slice of the Mock CRM client the source needs.
type ContactPoller interface {
	PollContacts(ctx context.Context, since time.Time) ([]connector.RawContact, error)
}

// MockCRMContactsSource polls Mock CRM contacts.
type MockCRMContactsSource struct{ Client ContactPoller }

func (MockCRMContactsSource) Spec() composer.Spec {
	return composer.Spec{Name: "mockcrm.contacts.source", Kind: composer.KindSource, System: connector.SourceSystem, Out: MockCRMContact, Sample: sampleContact}
}

func (s MockCRMContactsSource) Poll(ctx context.Context, since time.Time) ([]composer.Envelope, error) {
	raws, err := s.Client.PollContacts(ctx, since)
	if err != nil {
		return nil, err
	}
	out := make([]composer.Envelope, 0, len(raws))
	for _, r := range raws {
		env, err := envelopeOf(r)
		if err != nil {
			return nil, err
		}
		out = append(out, env)
	}
	return out, nil
}

func (MockCRMContactsSource) Retryable(err error) bool { return connector.IsRetryable(err) }

func (MockCRMContactsSource) Decode(payload []byte) (composer.Envelope, error) {
	var raw connector.RawContact
	if err := json.Unmarshal(payload, &raw); err != nil {
		return composer.Envelope{}, fmt.Errorf("decode mockcrm contact: %w", err)
	}
	return envelopeOf(raw)
}

func envelopeOf(raw connector.RawContact) (composer.Envelope, error) {
	payload, err := json.Marshal(raw)
	if err != nil {
		return composer.Envelope{}, fmt.Errorf("encode mockcrm contact %s: %w", raw.ID, err)
	}
	return composer.Envelope{ID: raw.ID, UpdatedAt: mapping.ContactUpdatedAt(raw), Payload: payload}, nil
}

// MockCRMContactToCanonical maps a Mock CRM contact to contact.v1.
type MockCRMContactToCanonical struct{}

func (MockCRMContactToCanonical) Spec() composer.Spec {
	return composer.Spec{Name: "mockcrm.contact.to_canonical", Kind: composer.KindMapper, In: MockCRMContact, Out: ContactV1}
}

func (MockCRMContactToCanonical) Map(in composer.Envelope) (composer.Envelope, error) {
	var raw connector.RawContact
	if err := json.Unmarshal(in.Payload, &raw); err != nil {
		return composer.Envelope{}, fmt.Errorf("decode mockcrm contact: %w", err)
	}
	c, err := mapping.ToContact(raw)
	if err != nil {
		return composer.Envelope{}, err
	}
	return encode(in.ID, c.SourceUpdatedAt, c)
}

// Fingerprint implements composer.Fingerprinter.
func (MockCRMContactToCanonical) Fingerprint(canonical json.RawMessage) (any, error) {
	var c schemas.Contact
	if err := json.Unmarshal(canonical, &c); err != nil {
		return nil, fmt.Errorf("decode contact.v1: %w", err)
	}
	return c.Fingerprint(), nil
}

func encode(id string, updatedAt time.Time, v any) (composer.Envelope, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return composer.Envelope{}, fmt.Errorf("encode %T: %w", v, err)
	}
	return composer.Envelope{ID: id, UpdatedAt: updatedAt, Payload: payload}, nil
}

const sampleContact = `{
  "id": "c1",
  "name": "Ada Lovelace",
  "email": "ada@example.com",
  "phone": "555-0100",
  "company": "Analytical Engines Ltd",
  "notes": [],
  "updatedAt": "2026-12-14T08:00:00.000Z"
}`
