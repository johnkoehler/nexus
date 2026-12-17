// Package blocks adapts existing connectors and mappers into composer
// blocks. Adapters hold no logic of their own: each decodes the envelope
// payload into the connector's or schema's typed struct and delegates.
package blocks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"nexus/internal/composer"
	connector "nexus/internal/connectors/mockcrm"
	mapping "nexus/internal/mapping/mockcrm"
	"nexus/internal/schemas"
	"nexus/internal/xref"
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
	return composer.Envelope{ID: raw.ID, System: connector.SourceSystem, UpdatedAt: mapping.ContactUpdatedAt(raw), Payload: payload}, nil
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
	return encode(in, c.SourceUpdatedAt, c)
}

// Fingerprint implements composer.Fingerprinter.
func (MockCRMContactToCanonical) Fingerprint(canonical json.RawMessage) (any, error) {
	var c schemas.Contact
	if err := json.Unmarshal(canonical, &c); err != nil {
		return nil, fmt.Errorf("decode contact.v1: %w", err)
	}
	return c.Fingerprint(), nil
}

// encode wraps v as the envelope that follows in: same record id and source
// system, the given modification time, v as the payload.
func encode(in composer.Envelope, updatedAt time.Time, v any) (composer.Envelope, error) {
	payload, err := json.Marshal(v)
	if err != nil {
		return composer.Envelope{}, fmt.Errorf("encode %T: %w", v, err)
	}
	return composer.Envelope{ID: in.ID, System: in.System, UpdatedAt: updatedAt, Payload: payload}, nil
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

// MockCRMContactWrite is the port type of a Mock CRM contact write.
const MockCRMContactWrite composer.PortType = "mockcrm.contact_write"

// MockCRMContactFromCanonical maps contact.v1 to what Nexus writes to Mock CRM
// (a single name string; notes and last-contacted are never sent).
type MockCRMContactFromCanonical struct{}

func (MockCRMContactFromCanonical) Spec() composer.Spec {
	return composer.Spec{Name: "mockcrm.contact.from_canonical", Kind: composer.KindMapper, In: ContactV1, Out: MockCRMContactWrite}
}

func (MockCRMContactFromCanonical) Map(in composer.Envelope) (composer.Envelope, error) {
	var c schemas.Contact
	if err := json.Unmarshal(in.Payload, &c); err != nil {
		return composer.Envelope{}, fmt.Errorf("decode contact.v1: %w", err)
	}
	return encode(in, in.UpdatedAt, mapping.FromContact(c))
}

// MockCRMContactWriter is the slice of the Mock CRM client the target needs.
// Mock CRM assigns its own ids and rejects duplicate emails.
type MockCRMContactWriter interface {
	CreateContact(ctx context.Context, w connector.ContactWrite) (connector.RawContact, error)
	UpdateContact(ctx context.Context, id string, w connector.ContactWrite) (connector.RawContact, error)
	FindContactByEmail(ctx context.Context, email string) (connector.RawContact, bool, error)
}

// MockCRMContactTarget upserts a contact into Mock CRM, which has no native
// upsert: update the contact linked in the xref table, else link to the one
// with the same email, else create. The link is keyed by the record's source
// system and id, taken from the envelope, so it works for any source.
type MockCRMContactTarget struct {
	Client MockCRMContactWriter
	XRef   xref.Store
}

func (MockCRMContactTarget) Spec() composer.Spec {
	return composer.Spec{Name: "mockcrm.contact.target", Kind: composer.KindTarget, System: connector.SourceSystem, In: MockCRMContactWrite}
}

func (t MockCRMContactTarget) Push(ctx context.Context, in composer.Envelope) error {
	var w connector.ContactWrite
	if err := json.Unmarshal(in.Payload, &w); err != nil {
		return fmt.Errorf("decode mockcrm contact write: %w", err)
	}
	src := xref.Ref{System: in.System, ID: in.ID}
	link := func(crmID string) error {
		return t.XRef.Link(ctx, src, xref.Ref{System: connector.SourceSystem, ID: crmID})
	}

	if id, ok, err := t.XRef.Target(ctx, src, connector.SourceSystem); err != nil {
		return err
	} else if ok {
		_, err := t.Client.UpdateContact(ctx, id, w)
		var apiErr *connector.APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusNotFound {
			return err
		}
		// Deleted in Mock CRM since it was linked: fall through and recreate.
	}

	if existing, found, err := t.Client.FindContactByEmail(ctx, w.Email); err != nil {
		return err
	} else if found {
		if _, err := t.Client.UpdateContact(ctx, existing.ID, w); err != nil {
			return err
		}
		return link(existing.ID)
	}

	created, err := t.Client.CreateContact(ctx, w)
	if err != nil {
		return err
	}
	return link(created.ID)
}
