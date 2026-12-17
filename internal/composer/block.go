// Package composer models workflows as data: a Flow is a graph of registered
// Blocks that can be validated (and, in later steps, compiled into a
// workflows.Workflow). See agents.md for the plan and design rules.
package composer

import (
	"encoding/json"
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
}

// Block is anything the registry can hold. Step 1 only needs the static
// description; execution methods are added in step 2 once the envelope
// handoff is exercised against a real workflow.
type Block interface {
	Spec() Spec
}

// Envelope is what flows along edges at run time. Blocks stay typed
// internally (each adapter decodes Payload into its own struct), while the
// engine handling edges stays non-generic. This is the resolution of the
// generics-vs-dynamic-graph question; see agents.md.
type Envelope struct {
	ID        string          `json:"id"`        // source record id
	UpdatedAt time.Time       `json:"updatedAt"` // source modification time (cursor)
	Payload   json.RawMessage `json:"payload"`
}
