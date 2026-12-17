package workflows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"nexus/internal/idempotency"
	"nexus/internal/platform"
	"nexus/internal/runs"
	"nexus/internal/xref"
)

// Workflow is what the web UI and main.go need from every sync workflow,
// independent of which entity it moves.
type Workflow interface {
	ID() string
	// Schema is the canonical schema this workflow maps through.
	Schema() string
	CursorKey() string
	// Describe returns a static description of the workflow for the UI.
	Describe() Definition
	Run(ctx context.Context) error
	// ReplayJSON re-runs one raw source record (JSON as stored in a run's
	// source payload) through mapping and the sink, bypassing the ledger.
	ReplayJSON(ctx context.Context, payload string) (runs.Record, error)
	// PreviewJSON maps a raw source record without any external write.
	PreviewJSON(payload string) (Preview, error)
}

// ErrSkipOrigin, returned (wrapped, with a reason) from a prepare or push
// step, marks the record SKIPPED_ORIGIN instead of failing it.
var ErrSkipOrigin = errors.New("skipped: record originated in the target")

// Preview is the result of a dry-run mapping.
type Preview struct {
	CanonicalJSON  string
	TargetJSON     string
	IdempotencyKey string
}

// Deps are the collaborators every workflow shares.
type Deps struct {
	Cursors platform.CursorStore
	Ledger  idempotency.Ledger
	Logger  *slog.Logger

	// Retry applies to polling the source (transient errors only). The zero
	// value means a single attempt. A failed push is not retried in-line:
	// it freezes the cursor and is retried by the next cycle.
	Retry platform.RetryPolicy

	// XRef maps records across systems. Workflows that write to a target
	// which assigns its own IDs (Mock CRM), or that must not echo records
	// back to where they came from, need it; others ignore it.
	XRef xref.Store

	// Runs is optional. When set, every record outcome is persisted for
	// the web UI; when nil, recording is silently skipped.
	Runs runs.Store
}

// mapped is one raw record after the pure mapping step, plus the side
// effects the engine may then perform. Closures keep the engine free of
// entity-specific types.
type mapped struct {
	canonical   any // stored and shown in the UI
	fingerprint any // hashed for idempotency (content, no timestamps)
	target      any // what will be written, shown in the UI
	updatedAt   time.Time

	// prepare, if non-nil, runs after the ledger check and before push; it
	// ensures dependencies exist (e.g. a deal's contact).
	prepare func(ctx context.Context) error
	push    func(ctx context.Context) error
}

// pipeline is the poll -> map -> dedupe -> push engine shared by every
// entity workflow. R is the connector's raw record type.
type pipeline[R any] struct {
	Deps

	id, schema, cursorKey, sourceSystem string

	poll         func(ctx context.Context, since time.Time) ([]R, error)
	isRetryable  func(error) bool
	rawID        func(R) string
	rawUpdatedAt func(R) time.Time // lenient: zero if unparsable
	mapRaw       func(R) (mapped, error)
	// decode rebuilds a raw record from a stored source payload (replay and
	// preview). Nil means plain json.Unmarshal into R, which suits every
	// hand-written workflow; composed flows need it to recover id and time.
	decode func(payload string) (R, error)
}

func (p *pipeline[R]) decodeRaw(payload string) (R, error) {
	if p.decode != nil {
		return p.decode(payload)
	}
	var raw R
	err := json.Unmarshal([]byte(payload), &raw)
	return raw, err
}

func (p *pipeline[R]) run(ctx context.Context) error {
	since, err := p.Cursors.Get(ctx, p.cursorKey)
	if err != nil {
		return fmt.Errorf("load cursor: %w", err)
	}

	var raws []R
	err = platform.Retry(ctx, p.Retry, p.isRetryable, func(ctx context.Context) error {
		var pollErr error
		raws, pollErr = p.poll(ctx, since)
		return pollErr
	})
	if err != nil {
		return fmt.Errorf("poll %s %s: %w", p.sourceSystem, p.id, err)
	}

	newCursor := since
	// cursorStuck freezes cursor advancement once a push fails, so the
	// failed record isn't skipped by the next poll — it gets retried
	// instead of silently lost. Records that already succeeded won't be
	// re-pushed: the ledger has them.
	cursorStuck := false
	advance := func(t time.Time) {
		if !cursorStuck && t.After(newCursor) {
			newCursor = t
		}
	}

	for _, raw := range raws {
		rec, updatedAt, err := p.handle(ctx, raw, since)
		if err != nil {
			return err
		}
		switch rec.Status {
		case runs.StatusSynced, runs.StatusSkippedIdempotent, runs.StatusSkippedOrigin:
			advance(updatedAt)
		case runs.StatusValidationFailed:
			// Not retryable: the same payload fails the same way. Move past
			// it; fixing the record in the source bumps updatedAt and
			// brings it back through the next poll.
			p.Logger.ErrorContext(ctx, "skipping unmappable record", "workflow", p.id, "id", rec.ExternalID, "error", rec.Error)
			advance(p.rawUpdatedAt(raw))
		case runs.StatusTargetError:
			p.Logger.ErrorContext(ctx, "failed to push record", "workflow", p.id, "id", rec.ExternalID, "error", rec.Error)
			cursorStuck = true
		}
	}

	if newCursor.After(since) {
		if err := p.Cursors.Set(ctx, p.cursorKey, newCursor); err != nil {
			return fmt.Errorf("save cursor: %w", err)
		}
	}
	return nil
}

// handle processes one raw record end to end: map, dedupe, push, persist
// the run, and mark the ledger on success. It returns the record's source
// timestamp (zero unless mapping succeeded).
func (p *pipeline[R]) handle(ctx context.Context, raw R, since time.Time) (runs.Record, time.Time, error) {
	rec, key, updatedAt := p.process(ctx, raw, true)
	rec.Cursor = since
	p.recordRun(ctx, rec)

	if rec.Status == runs.StatusSynced {
		if err := p.Ledger.MarkSeen(ctx, key); err != nil {
			return rec, updatedAt, fmt.Errorf("mark idempotency for %s: %w", p.rawID(raw), err)
		}
	}
	return rec, updatedAt, nil
}

// process maps raw and, unless the ledger says its content was already
// synced (checkLedger), pushes it. It never writes the ledger or cursor.
func (p *pipeline[R]) process(ctx context.Context, raw R, checkLedger bool) (runs.Record, idempotency.Key, time.Time) {
	rec := runs.Record{
		WorkflowID:    p.id,
		SourceSystem:  p.sourceSystem,
		ExternalID:    p.rawID(raw),
		SourcePayload: mustJSON(raw),
	}
	fail := func(status runs.Status, err error) (runs.Record, idempotency.Key, time.Time) {
		rec.Status, rec.Error = status, err.Error()
		return rec, idempotency.Key{}, time.Time{}
	}

	m, err := p.mapRaw(raw)
	if err != nil {
		return fail(runs.StatusValidationFailed, err)
	}
	rec.CanonicalPayload = mustJSON(m.canonical)
	rec.TargetPayload = mustJSON(m.target)

	key, err := p.key(rec.ExternalID, m)
	if err != nil {
		return fail(runs.StatusValidationFailed, err)
	}
	rec.IdempotencyKey = key.String()

	if checkLedger {
		seen, err := p.Ledger.Seen(ctx, key)
		if err != nil {
			return fail(runs.StatusTargetError, fmt.Errorf("check idempotency: %w", err))
		}
		if seen {
			rec.Status = runs.StatusSkippedIdempotent
			return rec, key, m.updatedAt
		}
	}

	skipOrFail := func(err error) (runs.Record, idempotency.Key, time.Time) {
		if errors.Is(err, ErrSkipOrigin) {
			rec.Status, rec.Error = runs.StatusSkippedOrigin, err.Error()
			return rec, key, m.updatedAt
		}
		return fail(runs.StatusTargetError, err)
	}
	if m.prepare != nil {
		if err := m.prepare(ctx); err != nil {
			return skipOrFail(err)
		}
	}
	if err := m.push(ctx); err != nil {
		return skipOrFail(err)
	}

	rec.Status = runs.StatusSynced
	return rec, key, m.updatedAt
}

func (p *pipeline[R]) key(sourceID string, m mapped) (idempotency.Key, error) {
	hash, err := idempotency.Hash(m.fingerprint)
	if err != nil {
		return idempotency.Key{}, err
	}
	return idempotency.Key{
		WorkflowID:   p.id,
		SourceSystem: p.sourceSystem,
		SourceID:     sourceID,
		PayloadHash:  hash,
	}, nil
}

func (p *pipeline[R]) replayJSON(ctx context.Context, payload string) (runs.Record, error) {
	raw, err := p.decodeRaw(payload)
	if err != nil {
		return runs.Record{}, fmt.Errorf("decode source payload: %w", err)
	}
	rec, _, _ := p.process(ctx, raw, false)
	return rec, nil
}

func (p *pipeline[R]) previewJSON(payload string) (Preview, error) {
	raw, err := p.decodeRaw(payload)
	if err != nil {
		return Preview{}, fmt.Errorf("invalid JSON: %w", err)
	}
	m, err := p.mapRaw(raw)
	if err != nil {
		return Preview{}, err
	}
	key, err := p.key(p.rawID(raw), m)
	if err != nil {
		return Preview{}, err
	}
	return Preview{
		CanonicalJSON:  mustJSON(m.canonical),
		TargetJSON:     mustJSON(m.target),
		IdempotencyKey: key.String(),
	}, nil
}

func (p *pipeline[R]) recordRun(ctx context.Context, rec runs.Record) {
	if p.Runs == nil {
		return
	}
	if _, err := p.Runs.Append(ctx, rec); err != nil {
		p.Logger.ErrorContext(ctx, "failed to persist run record", "external_id", rec.ExternalID, "error", err)
	}
}

func mustJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Sprintf("<marshal error: %v>", err)
	}
	return string(b)
}
