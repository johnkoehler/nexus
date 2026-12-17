package workflows

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"nexus/internal/composer"
	"nexus/internal/runs"
)

// ComposedWorkflow runs a composer.Flow through the same pipeline engine as
// the hand-written workflows, so cursors, ledger, retries and run records
// behave identically. Compose validates the flow once; running it is just
// source -> mappers... -> target over envelopes.
//
// Not yet supported (see composer/agents.md): prepare steps such as
// "ensure the Account exists", and origin/echo suppression. Flows that need
// them still use the hand-written workflows.
type ComposedWorkflow struct {
	Deps

	id, cursorKey, schema string

	source  composer.Source
	mappers []composer.Mapper
	target  composer.Target
	// canonicalAt is the index in mappers of the mapper producing the
	// canonical payload; fingerprint hashes that payload for idempotency.
	canonicalAt int
	fingerprint composer.Fingerprinter

	flow  composer.Flow
	chain []chainNode // nodes in order, source first (for Graph)
}

type chainNode struct {
	id   string
	spec composer.Spec
}

// composedRaw is the pipeline's raw record: an envelope that serialises as
// its payload, so run records show the source system's own JSON.
type composedRaw struct{ composer.Envelope }

func (r composedRaw) MarshalJSON() ([]byte, error) { return r.Payload, nil }

// Compose validates f against reg and binds its blocks into a workflow.
// The workflow ID is f.ID; the cursor key is "composer:<id>" so composed and
// hand-written workflows over the same source never share a cursor.
func Compose(d Deps, f composer.Flow, reg *composer.Registry) (*ComposedWorkflow, error) {
	if err := composer.Validate(f, reg); err != nil {
		return nil, err
	}
	w := &ComposedWorkflow{Deps: d, id: f.ID, cursorKey: "composer:" + f.ID, canonicalAt: -1, flow: f}

	next := map[string]string{}
	for _, e := range f.Edges {
		next[e.From] = e.To
	}
	nodes := map[string]composer.Node{}
	var start string
	for _, n := range f.Nodes {
		nodes[n.ID] = n
		if b, _ := reg.Get(n.Block); b.Spec().Kind == composer.KindSource {
			start = n.ID
		}
	}

	for cur := start; cur != ""; cur = next[cur] {
		n := nodes[cur]
		b, _ := reg.Get(n.Block)
		spec := b.Spec()
		w.chain = append(w.chain, chainNode{id: n.ID, spec: spec})
		switch spec.Kind {
		case composer.KindSource:
			src, ok := b.(composer.Source)
			if !ok {
				return nil, fmt.Errorf("compose %s: block %q is not executable as a source", f.ID, spec.Name)
			}
			w.source = src
		case composer.KindMapper:
			m, ok := b.(composer.Mapper)
			if !ok {
				return nil, fmt.Errorf("compose %s: block %q is not executable as a mapper", f.ID, spec.Name)
			}
			if fp, ok := b.(composer.Fingerprinter); ok && w.fingerprint == nil {
				w.fingerprint, w.canonicalAt, w.schema = fp, len(w.mappers), string(spec.Out)
			}
			w.mappers = append(w.mappers, m)
		case composer.KindTarget:
			t, ok := b.(composer.Target)
			if !ok {
				return nil, fmt.Errorf("compose %s: block %q is not executable as a target", f.ID, spec.Name)
			}
			w.target = t
		}
	}
	if w.fingerprint == nil {
		return nil, fmt.Errorf("compose %s: no mapper produces a canonical schema (none implements Fingerprinter)", f.ID)
	}
	return w, nil
}

func (w *ComposedWorkflow) ID() string        { return w.id }
func (w *ComposedWorkflow) Schema() string    { return w.schema }
func (w *ComposedWorkflow) CursorKey() string { return w.cursorKey }

func (w *ComposedWorkflow) Run(ctx context.Context) error { return w.pipeline().run(ctx) }

func (w *ComposedWorkflow) ReplayJSON(ctx context.Context, payload string) (runs.Record, error) {
	return w.pipeline().replayJSON(ctx, payload)
}

func (w *ComposedWorkflow) PreviewJSON(payload string) (Preview, error) {
	return w.pipeline().previewJSON(payload)
}

func (w *ComposedWorkflow) pipeline() *pipeline[composedRaw] {
	srcSpec := w.source.Spec()
	return &pipeline[composedRaw]{
		Deps:         w.Deps,
		id:           w.id,
		schema:       w.schema,
		cursorKey:    w.cursorKey,
		sourceSystem: srcSpec.System,
		isRetryable:  w.source.Retryable,
		rawID:        func(r composedRaw) string { return r.ID },
		rawUpdatedAt: func(r composedRaw) time.Time { return r.UpdatedAt },
		poll: func(ctx context.Context, since time.Time) ([]composedRaw, error) {
			envs, err := w.source.Poll(ctx, since)
			if err != nil {
				return nil, err
			}
			out := make([]composedRaw, len(envs))
			for i, e := range envs {
				out[i] = composedRaw{e}
			}
			return out, nil
		},
		decode: func(payload string) (composedRaw, error) {
			env, err := w.source.Decode([]byte(payload))
			return composedRaw{env}, err
		},
		mapRaw: w.mapRaw,
	}
}

func (w *ComposedWorkflow) mapRaw(raw composedRaw) (mapped, error) {
	cur := raw.Envelope
	var canonical composer.Envelope
	for i, m := range w.mappers {
		out, err := m.Map(cur)
		if err != nil {
			return mapped{}, err
		}
		cur = out
		if i == w.canonicalAt {
			canonical = out
		}
	}
	fp, err := w.fingerprint.Fingerprint(canonical.Payload)
	if err != nil {
		return mapped{}, err
	}
	final := cur
	return mapped{
		canonical:   json.RawMessage(canonical.Payload),
		fingerprint: fp,
		target:      json.RawMessage(final.Payload),
		updatedAt:   final.UpdatedAt,
		push:        func(ctx context.Context) error { return w.target.Push(ctx, final) },
	}, nil
}

func (w *ComposedWorkflow) Describe() Definition {
	steps := []Step{{"poll", "Source block " + w.source.Spec().Name}}
	for _, m := range w.mappers {
		s := m.Spec()
		steps = append(steps, Step{"map", fmt.Sprintf("%s: %s -> %s", s.Name, s.In, s.Out)})
	}
	steps = append(steps,
		Step{"idempotency check", "Skip (SKIPPED_IDEMPOTENT) if (workflow, source system, source id, payload hash) was already synced."},
		Step{"push", "Target block " + w.target.Spec().Name + ". A failure records TARGET_ERROR and freezes the cursor."},
	)
	return Definition{
		Description: "Composed flow " + w.id + " (built from registered blocks).",
		Source:      Endpoint{w.source.Spec().System, w.source.Spec().Name},
		Target:      Endpoint{w.target.Spec().System, w.target.Spec().Name},
		Steps:       steps,
		Notes:       []string{"Composed flows don't yet support prepare steps or origin/echo suppression."},
	}
}

var _ Workflow = (*ComposedWorkflow)(nil)

// SkippedFlow is a stored flow that could not be loaded as a workflow.
type SkippedFlow struct {
	ID  string
	Err error
}

// LoadComposed compiles every valid flow in store into a workflow. Flows that
// fail validation (drafts) or whose id collides with a taken workflow id are
// reported in skipped rather than failing startup. taken lists the ids of
// workflows already registered.
func LoadComposed(ctx context.Context, store composer.Store, reg *composer.Registry, d Deps, taken []string) (loaded []Workflow, skipped []SkippedFlow, err error) {
	flows, err := store.List(ctx)
	if err != nil {
		return nil, nil, fmt.Errorf("load composed flows: %w", err)
	}
	used := map[string]bool{}
	for _, id := range taken {
		used[id] = true
	}
	for _, f := range flows {
		if used[f.ID] {
			skipped = append(skipped, SkippedFlow{f.ID, fmt.Errorf("workflow id %q is already taken", f.ID)})
			continue
		}
		w, err := Compose(d, f, reg)
		if err != nil {
			skipped = append(skipped, SkippedFlow{f.ID, err})
			continue
		}
		used[f.ID] = true
		loaded = append(loaded, w)
	}
	return loaded, skipped, nil
}

// Graph returns the flow's real block chain, with port types on the edges.
func (w *ComposedWorkflow) Graph() Graph {
	var g Graph
	for i, n := range w.chain {
		detail := string(n.spec.In) + " → " + string(n.spec.Out)
		switch n.spec.Kind {
		case composer.KindSource:
			detail = "out: " + string(n.spec.Out)
		case composer.KindTarget:
			detail = "in: " + string(n.spec.In)
		}
		g.Nodes = append(g.Nodes, GraphNode{ID: n.id, Kind: nodeKinds[n.spec.Kind], Title: n.spec.Name, Detail: detail})
		if i > 0 {
			g.Edges = append(g.Edges, GraphEdge{From: w.chain[i-1].id, To: n.id, Label: string(w.chain[i-1].spec.Out)})
		}
	}
	return g
}

var nodeKinds = map[composer.Kind]string{
	composer.KindSource: NodeSource,
	composer.KindMapper: NodeMapper,
	composer.KindTarget: NodeTarget,
}
