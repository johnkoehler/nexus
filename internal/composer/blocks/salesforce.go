package blocks

import (
	"context"
	"encoding/json"
	"fmt"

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
	return encode(in.ID, in.UpdatedAt, mapping.FromContact(c))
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
