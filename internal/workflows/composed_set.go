package workflows

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"sync"

	"nexus/internal/composer"
)

// SkippedFlow is a stored flow that could not be loaded as a workflow.
type SkippedFlow struct {
	ID  string
	Err error
}

// SaveResult is the outcome of saving a flow.
type SaveResult struct {
	// Saved reports whether the flow was stored. It is false only when the
	// save was refused outright (empty id, or an id used by a built-in
	// workflow); a draft that fails validation is still saved.
	Saved bool
	// Live reports whether the flow validated and is now an active workflow.
	Live bool
	// Problems lists why it isn't (validation errors). The flow is still
	// stored as a draft.
	Problems []string
}

// ComposedSet owns the composed workflows: it loads stored flows at startup
// and swaps a flow's workflow in or out whenever it is saved or deleted, so
// editing on the canvas takes effect without a restart. Safe for concurrent
// use by the web UI and the poll loop.
type ComposedSet struct {
	deps     Deps
	store    composer.Store
	reg      *composer.Registry
	reserved map[string]bool
	onCreate func(ctx context.Context, id string) error

	mu   sync.RWMutex
	live map[string]*ComposedWorkflow
}

// NewComposedSet builds a set over store and reg. reserved lists the ids of
// hand-written workflows a flow may not take. onCreate, if set, runs when a
// flow is saved under a new id, before it goes live (main uses it to switch
// auto-poll off, since composed flows lack echo suppression).
func NewComposedSet(d Deps, store composer.Store, reg *composer.Registry, reserved []string, onCreate func(ctx context.Context, id string) error) *ComposedSet {
	r := map[string]bool{}
	for _, id := range reserved {
		r[id] = true
	}
	return &ComposedSet{deps: d, store: store, reg: reg, reserved: r, onCreate: onCreate, live: map[string]*ComposedWorkflow{}}
}

// Load compiles every stored flow. Drafts and id clashes are returned in
// skipped rather than failing startup.
func (s *ComposedSet) Load(ctx context.Context) (skipped []SkippedFlow, err error) {
	flows, err := s.store.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("load composed flows: %w", err)
	}
	for _, f := range flows {
		if s.reserved[f.ID] {
			skipped = append(skipped, SkippedFlow{f.ID, fmt.Errorf("workflow id %q is already taken", f.ID)})
			continue
		}
		w, err := Compose(s.deps, f, s.reg)
		if err != nil {
			skipped = append(skipped, SkippedFlow{f.ID, err})
			continue
		}
		s.mu.Lock()
		s.live[f.ID] = w
		s.mu.Unlock()
	}
	return skipped, nil
}

// Save stores f (a draft is fine) and, if it validates, makes it the live
// workflow for its id. A flow that no longer validates stops being live: the
// canvas never shows one version while another keeps running. An id that
// belongs to a hand-written workflow is refused outright.
func (s *ComposedSet) Save(ctx context.Context, f composer.Flow) (SaveResult, error) {
	if s.reserved[f.ID] {
		return SaveResult{Problems: []string{fmt.Sprintf("workflow id %q is already used by a built-in workflow", f.ID)}}, nil // not saved
	}
	if f.ID == "" {
		return SaveResult{Problems: []string{"flow id is required"}}, nil
	}
	_, existed, err := s.store.Get(ctx, f.ID)
	if err != nil {
		return SaveResult{}, err
	}
	if !existed && s.onCreate != nil {
		if err := s.onCreate(ctx, f.ID); err != nil {
			return SaveResult{}, fmt.Errorf("prepare new flow %s: %w", f.ID, err)
		}
	}
	if err := s.store.Save(ctx, f); err != nil {
		return SaveResult{}, err
	}

	w, err := Compose(s.deps, f, s.reg)
	s.mu.Lock()
	defer s.mu.Unlock()
	if err != nil {
		delete(s.live, f.ID)
		return SaveResult{Saved: true, Problems: problemsOf(err)}, nil
	}
	s.live[f.ID] = w
	return SaveResult{Saved: true, Live: true}, nil
}

// Delete removes a flow and its live workflow. Its cursor, ledger entries and
// run history are left in place.
func (s *ComposedSet) Delete(ctx context.Context, id string) error {
	if err := s.store.Delete(ctx, id); err != nil {
		return err
	}
	s.mu.Lock()
	delete(s.live, id)
	s.mu.Unlock()
	return nil
}

// Workflows returns the live composed workflows ordered by id.
func (s *ComposedSet) Workflows() []Workflow {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]Workflow, 0, len(s.live))
	for _, w := range s.live {
		out = append(out, w)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

// Preview dry-runs f against a raw source record without saving it or
// writing anywhere. f must validate.
func (s *ComposedSet) Preview(f composer.Flow, payload string) (Preview, error) {
	w, err := Compose(s.deps, f, s.reg)
	if err != nil {
		return Preview{}, err
	}
	return w.PreviewJSON(payload)
}

// Blocks lists the registered blocks (the canvas palette).
func (s *ComposedSet) Blocks() []composer.Spec { return s.reg.List() }

func (s *ComposedSet) Flows(ctx context.Context) ([]composer.Flow, error) { return s.store.List(ctx) }

func (s *ComposedSet) Flow(ctx context.Context, id string) (composer.Flow, bool, error) {
	return s.store.Get(ctx, id)
}

// IsLive reports whether id is currently an active workflow.
func (s *ComposedSet) IsLive(id string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.live[id]
	return ok
}

// Validate lists the problems with f without saving it; nil means valid.
func (s *ComposedSet) Validate(f composer.Flow) []string { return composer.Problems(f, s.reg) }

// problemsOf flattens a Compose error into display strings.
func problemsOf(err error) []string {
	var ve *composer.ValidationError
	if errors.As(err, &ve) {
		return ve.Problems
	}
	return []string{err.Error()}
}
