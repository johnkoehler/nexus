package composer

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Flow is a persisted, linear graph of block instances.
type Flow struct {
	ID    string `json:"id"`
	Name  string `json:"name,omitempty"`
	Nodes []Node `json:"nodes"`
	Edges []Edge `json:"edges"`
}

// Node is one instance of a registered block, with its config.
type Node struct {
	ID     string            `json:"id"`
	Block  string            `json:"block"` // Spec.Name in the registry
	Config map[string]string `json:"config,omitempty"`
	// X and Y are the node's canvas position. Presentation only: never
	// validated and never affect execution.
	X int `json:"x,omitempty"`
	Y int `json:"y,omitempty"`
}

// Edge connects the output of From to the input of To (node ids).
type Edge struct {
	From string `json:"from"`
	To   string `json:"to"`
}

// ParseFlow decodes a Flow from JSON, rejecting unknown fields so typos on
// a hand-edited flow surface early.
func ParseFlow(data []byte) (Flow, error) {
	var f Flow
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&f); err != nil {
		return Flow{}, fmt.Errorf("parse flow: %w", err)
	}
	return f, nil
}

// MarshalIndent renders the flow as stable, human-readable JSON.
func (f Flow) MarshalIndent() ([]byte, error) {
	out, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("marshal flow: %w", err)
	}
	return out, nil
}
