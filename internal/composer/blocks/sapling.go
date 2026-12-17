package blocks

import (
	"context"
	"encoding/json"
	"fmt"

	"nexus/internal/composer"
	connector "nexus/internal/connectors/sapling"
	mapping "nexus/internal/mapping/sapling"
	"nexus/internal/schemas"
)

// SAPlingCustomer is the port type of a SAPling customer write.
const SAPlingCustomer composer.PortType = "sapling.customer"

// SAPlingCustomerFromCanonical maps contact.v1 to a SAPling customer.
type SAPlingCustomerFromCanonical struct{}

func (SAPlingCustomerFromCanonical) Spec() composer.Spec {
	return composer.Spec{Name: "sapling.customer.from_canonical", Kind: composer.KindMapper, In: ContactV1, Out: SAPlingCustomer}
}

func (SAPlingCustomerFromCanonical) Map(in composer.Envelope) (composer.Envelope, error) {
	var c schemas.Contact
	if err := json.Unmarshal(in.Payload, &c); err != nil {
		return composer.Envelope{}, fmt.Errorf("decode contact.v1: %w", err)
	}
	return encode(in.ID, in.UpdatedAt, mapping.FromContact(c))
}

// CustomerUpserter is the slice of the SAPling client the target needs.
type CustomerUpserter interface {
	UpsertCustomer(ctx context.Context, customer connector.RawCustomer) error
}

// SAPlingCustomerTarget upserts a customer, de-duplicated on externalRef.
type SAPlingCustomerTarget struct{ Client CustomerUpserter }

func (SAPlingCustomerTarget) Spec() composer.Spec {
	return composer.Spec{Name: "sapling.customer.target", Kind: composer.KindTarget, System: connector.SourceSystem, In: SAPlingCustomer}
}

func (t SAPlingCustomerTarget) Push(ctx context.Context, in composer.Envelope) error {
	var raw connector.RawCustomer
	if err := json.Unmarshal(in.Payload, &raw); err != nil {
		return fmt.Errorf("decode sapling customer: %w", err)
	}
	return t.Client.UpsertCustomer(ctx, raw)
}
