// Package composer models workflows as data: a Flow is a graph of registered
// Blocks that can be validated (and, in later steps, compiled into a
// workflows.Workflow). See agents.md for the plan and design rules.
package composer

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// Kind is the role a block plays in a flow.
type Kind string

const (
	KindSource Kind = "source" // polls a system; has no input
	KindMapper Kind = "mapper" // pure transformation between two port types
	KindTarget Kind = "target" // writes to a system; has no output
)

// PortType names the shape of data on a port. Two flavours share one
// namespace so edges can be type-checked uniformly:
//   - canonical schemas, e.g. "contact.v1"
//   - system payloads, "<system>.<entity>", e.g. "salesforce.contact"
type PortType string

// Field describes one config value a block instance needs (shown as a form
// on the canvas). Values are plain strings; blocks parse their own.
type Field struct {
	Name     string `json:"name"`
	Label    string `json:"label,omitempty"`
	Required bool   `json:"required,omitempty"`
}

// Spec is the static description of a block: what the canvas palette shows
// and what validation checks. In is empty for sources, Out for targets.
type Spec struct {
	Name   string   `json:"name"` // unique registry key, e.g. "mockcrm.contacts.source"
	Kind   Kind     `json:"kind"`
	System string   `json:"system,omitempty"` // external system touched, if any
	In     PortType `json:"in,omitempty"`
	Out    PortType `json:"out,omitempty"`
	Config []Field  `json:"config,omitempty"`
	// Sample, for sources, is an example raw record the canvas offers as
	// preview input.
	Sample string `json:"sample,omitempty"`
}

// Source polls a system. Poll returns records changed strictly after since,
// oldest first. Decode rebuilds an Envelope from a stored raw payload (replay,
// preview, later webhooks) without polling.
type Source interface {
	Block
	Poll(ctx context.Context, since time.Time) ([]Envelope, error)
	Retryable(err error) bool
	Decode(payload []byte) (Envelope, error)
}

// Mapper is a pure transformation between two port types. It keeps the
// envelope's ID and normally its UpdatedAt.
type Mapper interface {
	Block
	Map(in Envelope) (Envelope, error)
}

// Fingerprinter is implemented by a mapper whose output is a canonical
// schema. It returns the value hashed for idempotency (content, no
// timestamps). Its Spec().Out also names the flow's canonical schema.
type Fingerprinter interface {
	Fingerprint(canonical json.RawMessage) (any, error)
}

// Target writes one envelope to a system. It must be an idempotent upsert.
type Target interface {
	Block
	Push(ctx context.Context, in Envelope) error
}

// Block is anything the registry can hold. Executable blocks also implement
// Source, Mapper or Target according to their Kind.
type Block interface {
	Spec() Spec
}

// Envelope is what flows along edges at run time. Blocks stay typed
// internally (each adapter decodes Payload into its own struct), while the
// engine handling edges stays non-generic. This is the resolution of the
// generics-vs-dynamic-graph question; see agents.md.
type Envelope struct {
	ID        string          `json:"id"`        // source record id
	System    string          `json:"system"`    // source system the record came from
	UpdatedAt time.Time       `json:"updatedAt"` // source modification time (cursor)
	Payload   json.RawMessage `json:"payload"`
}

// ErrSkipOrigin is returned (wrapped, with a reason) by a Mapper to say the
// record originated in the flow's target, so writing it back would echo it. The
// mapper must still return the fully mapped envelope: the workflow records the
// run as SKIPPED_ORIGIN and shows the payloads, but does not push.
var ErrSkipOrigin = errors.New("record originated in the target")
