# agents.md — `internal/composer` (Canvas Workflow Composition, EXPERIMENT)

> Branch: `experiment/canvas-workflow-composer`. Nothing here is wired into
> `cmd/nexus` until the plan below is agreed. Inherits the root `agents.md`;
> this file only records what is different or new.

## Purpose

Today a workflow such as `salesforce/sync_contacts` is hand-written Go: a
`pipeline[T]` is assembled from a poll func, a mapper, and a push closure
(`internal/workflows/*.go`). The goal of this experiment is to let a user
**compose** that same shape on a simple canvas in the web UI:

```text
[Source: poll X] -> [Map: X -> contact.v1] -> [Map: contact.v1 -> Y] -> [Target: upsert Y]
```

Connectors, mappers and canonical schemas stay in Go. The canvas only
**wires registered building blocks together**; it does not author mapping
rules or call vendor APIs.

## Scope exception (read first)

The root `agents.md` lists a visual workflow builder and a JS build pipeline as
**out of scope**. This package is an explicit, user-requested exception for
learning purposes. Keep it as small as possible:

- A flow is **linear first** (source -> map* -> target). Branching, fan-out
  (`fanout/sync_contacts`), and conditions come later, if at all.
- No Node, no bundler, no framework. If the canvas needs JS, it is one
  hand-written, embedded, dependency-free file (vanilla JS + inline SVG),
  with all logic that matters kept server-side in Go.
- No new infrastructure: flows persist in the existing `nexus.db` SQLite.

## Concepts

| Concept | Meaning |
| --- | --- |
| **Block** | A registered, typed building block: `source`, `mapper`, `target`, (later `guard`). Declares its input/output **schema** (e.g. `contact.v1`) and a config schema. |
| **Registry** | Go-side catalogue of blocks, built in `main.go` from the existing connectors/mappers. The only way a block exists. |
| **Flow** | A persisted, versioned graph of block instances + edges + per-block config. Pure data (JSON). |
| **Compiler** | Validates a Flow and turns it into a `workflows.Workflow`, reusing `pipeline[T]` so cursors, ledger, xref, runs and retries behave exactly as for hand-written workflows. |

Edges are only valid when the upstream output schema equals the downstream
input schema (`contact.v1` -> `contact.v1`). That type check is the main thing
the canvas teaches; do it in Go, not in the browser.

## Proposed layout

```text
internal/composer/
├── agents.md        # this file
├── flow.go          # Flow, Node, Edge structs + JSON (de)serialisation
├── block.go         # Block interface, Kind, Port (schema name), config schema
├── registry.go      # Registry: Register/Get/List; populated in main.go
├── validate.go      # graph + schema-compatibility validation, clear errors
├── (compile)        # lives in internal/workflows/composed.go — see Dependency direction
├── store.go         # SQLite flow store (flows table, versioned)
├── blocks/          # thin adapters exposing existing connectors/mappers as Blocks
│   ├── mockcrm.go
│   ├── salesforce.go
│   └── sapling.go
└── *_test.go        # table-driven; fixtures only, no network
```

The canvas UI itself belongs in `internal/web` (`templates/composer.html`,
`static/composer.js|css`, handlers in a new `composer_handlers.go`), keeping
HTTP concerns out of this package. This package must **not** import
`internal/web`.

## Dependency direction (decided in step 2)

`workflows` imports `composer` (and `composer/blocks`), never the reverse:
`pipeline[T]` is unexported, so `Compose` lives in `internal/workflows/composed.go`
and wraps `pipeline[composedRaw]`. `composer` stays pure (model, registry,
validation); `composer/blocks` imports connectors/mappers/schemas only.
Executable blocks implement `Source` / `Mapper` / `Target` (`block.go`); a
mapper whose output is canonical also implements `Fingerprinter`, which gives
the idempotency hash and names the flow's schema. The only engine change was
an optional `decode` hook on `pipeline` so replay/preview can rebuild an
envelope (id + time) from a stored source payload.

Composed flows use workflow ID = `Flow.ID` and cursor key `composer:<id>`
(not `<source>:<entity>:<target>`), so they never share a cursor with a
hand-written twin.

**Known gaps** (flows needing these stay hand-written for now): `prepare`
steps (ensure Account/Contact first), origin/echo suppression via xref, and
fan-out. They map onto the open questions below.

## Persistence and loading (step 3)

- `flows` table (in `platform.OpenDB`'s schema): `id`, JSON `definition`,
  `updated_at`. It is configuration, so `DBResetter` does not clear it.
- `Store.Save` accepts invalid flows (drafts); validation gates *running*.
  No version history yet (still an open question).
- `workflows.LoadComposed` compiles valid flows at startup; drafts and ids
  that collide with hand-written workflows are logged and skipped, never fatal.
  (Superseded by step 5: `ComposedSet` swaps flows live, no restart.)
- `main.go` seeds `blocks.SampleContactsFlow()` into an empty store with
  auto-poll **off**: composed flows lack echo suppression, so unattended
  they would write contacts created from Salesforce back to it as duplicates.
  Run it with *Poll Now*.

## Canvas (step 4, read-only)

- `workflows.Graph` / `GraphNode` / `GraphEdge` (`definition.go`) is the
  drawable shape. `ComposedWorkflow` implements `Grapher` with its real block
  chain (port types on the edges); every other workflow gets
  `GraphOf`'s approximation from `Describe()`: source, map/idempotency/prepare
  steps, target. The approximation is documentation, not structure.
- `internal/web/canvas.go` lays the graph out in Go and the `canvas` template
  emits inline SVG, so there is no JS yet. Chains of up to 3 nodes are one row;
  longer ones wrap into a serpentine (rows alternate direction, joined by short
  vertical edges) so the drawing fills the page. The diagram is a *view* of the
  Workflows page, not a separate screen: `GET /workflows[/{id}]` shows one
  workflow at a time with the list on the left and Diagram / Details tabs
  (`?view=diagram|details`, default diagram). `/canvas[/{id}]` redirects there.
- Step 5 will need real interaction (drag, connect). Keep layout/validation in
  Go and add at most one embedded vanilla JS file.

## Editable canvas (step 5)

- `workflows.ComposedSet` owns the live composed workflows (mutex-guarded):
  `Load` at startup, `Save` (stores drafts; validates; swaps the workflow in,
  or takes it off the air if it no longer validates), `Delete`, `Preview`,
  `Validate`. The poll loop reads it through `AutoPoller.Extra`; the web server
  through `Server.WithComposer`. New flow ids start with auto-poll **off**
  (the `onCreate` hook), and ids of built-in workflows are refused.
- Routes (`web/composer_handlers.go`): `GET /composer[/{id}]` (editor),
  `POST /composer/api/validate`, `PUT /composer/api/flows` (save),
  `DELETE /composer/api/flows/{id}`, `POST /composer/api/preview`. The JSON
  endpoints require `Content-Type: application/json` and cap the body at 1 MiB.
- `static/composer.js` (the only JS, vanilla, embedded) draws the flow and edits
  its JSON; it calls `validate` after every change and shows the server's
  problems. It enforces one rule itself, for usability: a node has at most one
  incoming and one outgoing connection, so connecting replaces. Everything else
  (types, counts, connectivity, id format) is the server's verdict.
- `Node.X/Y` store positions (presentation only). Flow ids must match
  `<target>/<flow>` (lower case) so they are safe in URLs and cursor keys.
- Added blocks: `sapling.customer.from_canonical` and `sapling.customer.target`,
  so the palette can build a second flow and demonstrate type rejection
  (a SAPling mapper cannot feed the Salesforce target).
- **Not done:** no block declares config fields yet, so the inspector's settings
  form is wired but empty (blocks are singletons bound to clients; per-node
  config needs per-node block instances). No undo, multi-select, zoom or
  fan-out. Editing a flow's id is disabled (it would orphan the stored one);
  delete and recreate instead.
- Browser behaviour was verified with a throwaway Chrome DevTools script
  (palette, connect, drag, validate, preview, save, mismatch, delete). It is not
  part of `go test`.

## Blocks and the reverse direction

The palette covers both directions for contacts. Mock CRM -> canonical ->
Salesforce / SAPling: `mockcrm.contacts.source`, `mockcrm.contact.to_canonical`,
`salesforce.contact.from_canonical` + `.target`, `sapling.customer.from_canonical`
+ `.target`. Salesforce -> canonical -> Mock CRM: `salesforce.contacts.source`,
`salesforce.contact.to_canonical`, `mockcrm.contact.from_canonical`,
`mockcrm.contact.target`. Blocks are bound to connectors through
`blocks.Clients` (any field may be nil when a flow is only validated/previewed).

- `Envelope.System` carries the source system next to `Envelope.ID`, so a target
  that must remember a link (Mock CRM assigns its own ids, so
  `mockcrm.contact.target` does update-by-xref, else link-by-email, else create)
  keys it by `(system, id)` without knowing which source fed it.
- `composer.ErrSkipOrigin`: a mapper that can tell from the record alone that it
  originated in the target (a Salesforce contact carrying `Nexus_External_Id__c`)
  returns the finished envelope *and* this error; the workflow shows every
  payload but records SKIPPED_ORIGIN and does not push. The xref-based check in
  the Mock CRM -> Salesforce workflows still can't be expressed as a block.
- Gap: no Account/organisation linking in the reverse flow (`mockcrm/sync_contacts`
  ensures the Account's organisation first via a prepare step). A composed
  Salesforce -> Mock CRM flow creates contacts without an organisation link.
- The reverse flow is proven equivalent to the hand-written
  `mockcrm/sync_contacts` (minus the organisation link) in `composed_test.go`.

## Design rules

1. **Compose, don't reimplement.** Compiled flows must run through the same
   `pipeline[T]` engine. If it can't be reused as-is, refactor the engine
   minimally in `internal/workflows` rather than forking behaviour here.
2. **Generics vs. a dynamic graph.** `pipeline[T]` is generic over the raw
   source type; a runtime graph is not. Blocks therefore exchange a small
   non-generic envelope (raw JSON + id + updatedAt) at the edges, and each
   source/mapper/target block adapter does its own typed decode. Decide this
   in step 1 of the plan and record the decision below.

   **Decision (step 1): non-generic `Envelope`.** Edges carry
   `Envelope{ID, UpdatedAt, Payload json.RawMessage}`; each block adapter
   decodes `Payload` into its own typed struct. `Spec.In`/`Out` are
   `PortType`s sharing one namespace: canonical schemas (`contact.v1`) and
   system payloads (`<system>.<entity>`, e.g. `salesforce.contact`). So a flow
   is `source(out: mockcrm.contact) -> to_canonical(contact.v1) ->
   from_canonical(salesforce.contact) -> target(in: salesforce.contact)`, and
   one equality check types every edge. Step 1 blocks are descriptors only
   (`Block.Spec()`); execution methods arrive in step 2.
3. **Identity is data.** Compiled workflow IDs follow `<target>/<flow>` and
   cursor keys follow `<source>:<entity>:<target>` (root `agents.md`), derived
   from the flow's blocks, so composed and hand-written workflows never collide.
4. **Validation before side effects.** A flow that fails `validate` can be
   saved as a draft but never run or scheduled.
5. **Idempotency/echo suppression are block concerns,** not canvas concerns:
   the target block (or a guard block) declares its xref/origin behaviour; the
   canvas just shows it.
6. **Explicit dependencies,** no globals: registry, store and clock are passed
   in. Wrap errors with `%w`; log with `*slog.Logger`.
7. **Preview first.** Every flow supports a dry run (`PreviewJSON` equivalent):
   source sample -> canonical -> target payload, zero external writes.

## Plan (steps, each ending green: `go build ./... && go vet ./... && go test ./...`)

1. **Spike the model. (DONE)** Define `Block`, `Flow`, `Registry`; record the
   generics-vs-envelope decision here. Tests: flow JSON round-trip, validation
   table (missing target, schema mismatch, two sources).
2. **Reproduce one existing workflow as data. (DONE)** Register Mock CRM contacts
   source, `ToContact`, `FromContact` (Salesforce), and the Salesforce
   upsert target; compile the flow equivalent to `salesforce/sync_contacts`;
   prove with a test that it yields identical run records to the hand-written
   one against fixtures.
3. **Persist + run. (DONE)** `store.go`, plus loading compiled flows into the
   existing runner alongside hand-written workflows (UI shows both).
4. **Read-only canvas. (DONE)** Render a flow (and the hand-written workflows
   converted via `Describe()`) as boxes and arrows with inline SVG.
5. **Editable canvas. (DONE)** Palette of registered blocks, drag to place, click
   ports to connect, per-block config form, server-side validation errors
   shown inline, Save / Preview / Run.
6. **Stretch:** second mapper hop (`salesforce -> contact.v1 -> sapling`),
   fan-out to multiple targets, guard blocks.

## Open questions

- Can every existing workflow be expressed as source -> map -> target, or do
  `prepare` steps (e.g. ensure Account before Contact) need their own
  `dependency` block kind?
- Where does the webhook/event trigger fit: a second source kind, or a flow
  property?
- Flow versioning: edit-in-place with history, or immutable versions that a
  workflow ID points at?

## Testing

Table-driven, colocated, fixture-only (`testdata/`); no network in `go test`.
Equivalence tests (step 2) are the safety net: a composed flow must match its
hand-written twin before it is trusted.
