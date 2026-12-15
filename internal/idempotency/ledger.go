// Package idempotency prevents duplicate writes/side effects across
// retries, cursor resets and re-runs by tracking which
// (workflow, source system, source record, content hash) tuples have
// already been processed.
package idempotency

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// Key identifies one version of one source record within one workflow.
// Because it includes a hash of the record's *content* (not its
// last-modified timestamp), re-touching a record without changing it, or
// resetting a cursor, resolves to "already processed".
type Key struct {
	WorkflowID   string
	SourceSystem string
	SourceID     string
	PayloadHash  string
}

func (k Key) String() string {
	return k.WorkflowID + "|" + k.SourceSystem + "|" + k.SourceID + "|" + k.PayloadHash
}

// Ledger tracks which keys have already been processed.
type Ledger interface {
	Seen(ctx context.Context, key Key) (bool, error)
	MarkSeen(ctx context.Context, key Key) error
}

// Hash returns a stable hex SHA-256 of v's JSON encoding. encoding/json
// sorts map keys and emits struct fields in declaration order, so equal
// values always hash equally.
func Hash(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("hash payload: %w", err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}
