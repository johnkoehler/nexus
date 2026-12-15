// Package runs persists per-record sync outcomes (source/canonical/target
// payloads, idempotency key, status) so the web UI can answer "what
// happened to record X, and why" without reading stdout logs.
package runs

import (
	"context"
	"time"
)

type Status string

const (
	StatusSynced            Status = "SYNCED"
	StatusSkippedIdempotent Status = "SKIPPED_IDEMPOTENT"
	StatusValidationFailed  Status = "VALIDATION_FAILED"
	StatusTargetError       Status = "TARGET_ERROR"
)

// Record is one record's outcome from one workflow run cycle.
type Record struct {
	ID           string
	WorkflowID   string
	SourceSystem string
	ExternalID   string
	Status       Status

	// Payloads are pretty-printed JSON, captured at each stage. Canonical
	// and Target are empty if the record didn't get that far.
	SourcePayload    string
	CanonicalPayload string
	TargetPayload    string

	IdempotencyKey string
	Cursor         time.Time
	Error          string
	CreatedAt      time.Time
}

// Store persists Records. Append assigns ID and CreatedAt if unset.
type Store interface {
	Append(ctx context.Context, rec Record) (Record, error)
	// List returns records, newest first.
	List(ctx context.Context) ([]Record, error)
	Get(ctx context.Context, id string) (Record, bool, error)
}
