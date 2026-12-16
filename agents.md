# AGENTS.md — Nexus (Lightweight Go iPaaS Skeleton)

## Purpose & Learning Scope
**Nexus** is a lightweight, hands-on **iPaaS (Integration Platform as a Service)** skeleton written in idiomatic Go.
The goal is **learning by doing**, not building a full production platform—keep scope lean, readable, and easy to iterate on while practicing core iPaaS mechanics against real, inspectable endpoints:
- **Incremental Polling & Watermarking:** Fetching changes via `updated_since` cursors and handling pagination (`limit` / `offset`).
- **Event-Driven Ingestion (Webhooks):** Receiving async `WEBHOOK_URL` notifications (`created`, `updated`, `deleted`, `reset`) and reconciling them with polling state.
- **Adapters / Connectors:** Isolating external system APIs, bearer-token auth, and vendor quirks behind clean Go interfaces.
- **Domain-Scoped Canonical Mapping:** Transforming between system payloads and focused domain schemas (`organisation.v1`, `contact.v1`, `deal.v1`, `lead.v1`, `activity.v1`) without a monolithic schema.
- **Workflows & Side-Effect Orchestration:** Executing `poll/event -> validate -> map -> upsert/action` with clear step boundaries, retries, and referential ordering (e.g., syncing `Contact` before `Deal`).
- **Idempotency & Loop Prevention:** Preventing duplicate writes across retries, cursor resets, and bi-directional sync loops (`echo` suppression).

### Target Systems
1. **Mock CRM (Primary Local System):** The single-binary Go + SQLite CRM (`http://localhost:8080`). Provides deterministic seed data, `updated_since` polling, `WEBHOOK_URL` change events, domain actions (`/convert`, `/notes`, `/emails/simulate`), and a `/admin` DB browser to verify side effects.
2. **SAPling (`http://localhost:8100`):** Sibling document-and-ledger mock (`../SAPling`), API-key auth (`X-API-Key`). Contacts land as Customers; it owns credit limit, terms and blocked, so Nexus never sends them. No native upsert: Nexus relies on `externalRef` (create is idempotent on it) and PATCHes with `If-Match`.
3. **Salesforce (Sandbox / Fixture Target):** Enterprise CRM counterpart used to practice mapping rich vendor schemas (`Contact`, `Lead`, `Opportunity`, `Task`) into canonical models and back.

---

## Core Architectural Principles
1. **Keep it lightweight first:** Prefer standard library packages (`net/http`, `log/slog`, `encoding/json`), single-file SQLite (`modernc.org/sqlite`, matching the Mock CRM stack) for persisted cursors/run history, and explicit code over heavy frameworks or message brokers.
2. **Idiomatic Go & Clean Code:**
   - Small, cohesive functions with early returns and explicit error wrapping (`fmt.Errorf("...: %w", err)`).
   - Accept interfaces, return concrete types (or narrow domain structs).
   - Avoid global mutable state; pass dependencies (`context.Context`, clocks, stores, loggers) explicitly.
   - Keep `internal/` private to the module.
3. **Domain-scoped canonical schemas over a monolith** (named by entity and version, e.g. `contact.v1` — never by a system or system kind like "crm" or "erp", since any system can be a source or a target):
   - Do **not** build one giant `CanonicalEverything` struct.
   - Scope schemas to specific entities (`organisation.v1`, `contact.v1`, `lead.v1`, `deal.v1`, `activity.v1`) containing only the fields needed for cross-system orchestration.
   - Keep system-specific quirks isolated in connector/mapper layers—for example, Mock CRM stores `Contact.notes` as `"<UTC_timestamp>|<text>"` strings, deals reference `contactId` directly (no separate `Account` object), and lead conversion is a server-side transaction (`POST /api/leads/{id}/convert`).
4. **Explicit boundaries between layers:**
   - Connectors know external HTTP paths, auth headers, and raw JSON DTOs; workflows never parse raw vendor JSON directly.
   - Mappers translate cleanly and deterministically; side effects (API calls, cursor updates, ledger writes) live in connectors and workflows.

---

## Mock CRM Integration Contract (Reference)
When building `internal/connectors/mockcrm`, align directly with the Mock CRM's conventions:
- **Auth & Health:** `GET /health` is unauthenticated (use for dashboard health checks). All `/api/*` routes require `Authorization: Bearer <MOCKCRM_API_TOKEN>`.
- **Polling & Pagination:** `GET /api/{resource}?updated_since=<RFC3339>&limit=100&offset=0` across `leads`, `contacts`, `deals`, `activities`, and `emails`. Timestamps are fixed-width UTC (`2006-01-02T15:04:05.000Z`).
- **CRUD & Partial Updates:** `POST /api/{resource}` creates; `PATCH /api/{resource}/{id}` performs partial updates (omitted fields keep their existing values).
- **Referential Integrity & Errors:** Mock CRM returns `{"error": {"code": "...", "message": "..."}}` (`400/401/404/409`). Notably:
  - Creating a `Deal` requires an existing `contactId`—workflows must upsert `Contact` before `Deal`.
  - Deleting a `Contact` that still owns deals returns `409 Conflict`.
  - `POST /api/emails` auto-links `contactId` (case-insensitive email match) and the contact's most recent open `dealId`, and updates `lastContactedAt`.
- **Webhooks & Resets:** If Mock CRM runs with `WEBHOOK_URL=http://localhost:8081/webhooks/mockcrm`, it fires async `POST` payloads:
  `{"event": "created"|"updated"|"deleted"|"reset", "resource": "leads"|"contacts"|"deals"|"activities"|"emails"|"all", "id": "..."}`.
  - Receiving `{"event": "reset", "resource": "all"}` (triggered via Mock CRM's `/api/admin/reset`) is a prime iPaaS exercise: Nexus should flag or reset its Mock CRM cursors/idempotency watermark so re-seeded records can sync cleanly.

---

## Workflow Naming

Workflow IDs are `<target system>/<flow>`: `salesforce/sync_organisations` (Mock CRM organisation -> Account), `mockcrm/sync_organisations` (Account -> organisation), `salesforce/sync_contacts`, `mockcrm/sync_contacts` (Salesforce -> Mock CRM, the reverse direction), `sapling/sync_contacts`, `fanout/sync_contacts` (one poll, writes to every target), `salesforce/sync_leads`, `salesforce/sync_deals`. Each has its own cursor key (`mockcrm:contacts:<target>`), so workflows over the same source advance independently. IDs contain a slash, so web routes use the path-escaped form (`/workflows/salesforce%2Fsync_contacts`).

---

## Folder Structure

```text
nexus/
├── AGENTS.md
├── go.mod
├── cmd/
│   └── nexus/
│       └── main.go               # Wires config, SQLite stores, connectors, mappers, web UI & pollers
├── internal/
│   ├── connectors/               # External system integrations (HTTP clients, auth, raw DTOs)
│   │   ├── sapling/           # SAPling client (customers upsert on externalRef) + offline fixture
│   │   ├── mockcrm/              # Mock CRM client (updated_since poller, CRUD, health, raw DTOs)
│   │   └── salesforce/           # Salesforce client / fixture adapter & raw payload types
│   ├── schemas/                  # Canonical, system-neutral contracts & validation: contact.go, lead.go, deal.go (one file per entity)
│   ├── mapping/                  # Pure raw <-> canonical transformation, one folder per system
│   │   ├── mockcrm/              # to_contact.go, to_lead.go, to_deal.go (Mock CRM -> canonical), from_contact.go (canonical -> Mock CRM write)
│   │   ├── salesforce/           # to_contact.go (Salesforce -> canonical), from_contact.go, from_lead.go, from_deal.go (canonical -> Salesforce)
│   │   └── sapling/              # from_contact.go (canonical -> SAPling customer)
│   ├── workflows/                # Orchestration loops, webhook handlers, dependency order & retries
│   ├── idempotency/              # Deduplication keys, content hashes, external-ID cross-reference map
│   ├── runs/                     # SQLite-backed per-record run history (source/canonical/target payloads)
│   ├── platform/                 # Shared helpers: clock, config, cursor store, exponential backoff, slog
│   └── web/                      # Thin observability & manual-testing UI
│       ├── server.go             # net/http routes (UI + /webhooks/mockcrm receiver)
│       ├── templates/            # html/template files, embedded via //go:embed
│       └── static/               # CSS only — no JS build pipeline
└── testdata/                     # Sample JSON fixtures matching Mock CRM & Salesforce payloads

```

---

## Core iPaaS Scenarios to Practice

Use these progressive exercises to explore iPaaS architecture end-to-end:

1. **Cursor Polling (`Mock CRM -> Canonical -> Target`):** Poll `GET /api/contacts?updated_since=...`, map to `contact.v1` (splitting its single `name` into first/last), persist the new high-water mark cursor only after a batch succeeds.
2. **Idempotency & Cursor Reset:** Click **Reset Cursor** in Nexus (or trigger `POST /api/admin/reset` in Mock CRM) and verify already-synced records resolve to `SKIPPED_IDEMPOTENT` via `(workflow_id, source_system, source_id, payload_hash)`.
3. **Referential Dependency Ordering:** Sync `Deals` by resolving or upserting the linked `Contact` first so foreign-key (`contactId`) constraints never fail on out-of-order updates.
4. **Webhook + Polling Hybrid:** Point Mock CRM's `WEBHOOK_URL` at Nexus (`POST /webhooks/mockcrm`). On `created`/`updated`, fetch the latest record via `GET /api/{resource}/{id}` (thin-event pattern) rather than trusting webhook payload order alone.
5. **Bi-Directional Sync & Echo Suppression:** (started for contacts: `mockcrm/sync_contacts` + the `xref` table + `SKIPPED_ORIGIN`; ownership follows origin, no per-field conflict resolution yet) Sync updates in both directions without infinite loops by tracking last-synced payload hashes or origin metadata in `internal/idempotency`.

---

## Out of Scope

To keep this a learning skeleton rather than a production platform, avoid introducing:

* Message brokers/queues (Kafka, RabbitMQ, SQS) — an in-process poll loop + HTTP webhook endpoint is enough.
* Multi-tenant auth, RBAC, or a drag-and-drop/visual workflow builder.
* Distributed coordination (leader election, horizontal scaling, sharding).
* Heavy frameworks, DI containers, or code generators — plain constructors and interfaces are sufficient.
* Production-grade secrets management — env vars (optionally via a local `.env`, untracked) are fine.

---

## Configuration & Secrets

Loaded once in `cmd/nexus/main.go` and passed down explicitly—no global config singleton:

* `NEXUS_WEB_ADDR` (default `:8081` so it runs cleanly alongside Mock CRM on `:8080`)
* `NEXUS_DB_PATH` (default `nexus.db`)
* `MOCKCRM_BASE_URL` (default `http://localhost:8080`)
* `MOCKCRM_API_TOKEN` (bearer token printed by Mock CRM at startup)
* `SAPLING_BASE_URL` / `SAPLING_API_KEY` (optional, set together; offline fixture otherwise)
* `POLL_INTERVAL` (e.g., `15s`)
* Salesforce sandbox env vars (optional; `testdata/` fixtures work offline)

Never commit real tokens or credentials. Use `testdata/` fixtures and a local, untracked `.env` for live runs.

## Error Handling, Retries & Logging

* Wrap errors with context via `fmt.Errorf("...: %w", err)`; let callers decide whether to retry or abort.
* Workflows own retry/backoff policy (e.g., a small exponential-backoff helper in `internal/platform`); connectors and mappers stay retry-agnostic and classify errors (e.g., `409 Conflict` or `400 Bad Request` as non-retryable validation/domain errors vs. `5xx`/network timeouts as retryable).
* Use the standard library `log/slog` for structured logging; pass a `*slog.Logger` explicitly.

## Testing Conventions

* Favor table-driven tests colocated with the code under test (`_test.go`).
* Connector and mapping tests run against `testdata/` fixtures—no network calls in `go test`.
* Include an opt-in integration test tag (`//go:build integration`) for running workflows against a live local Mock CRM instance.
* `go build ./...`, `go vet ./...`, and `go test ./...` should stay green at each step.

## Web UI (Observability & Manual Testing)

The goal of the UI is **seeing and poking at** the sync, not authoring it — schemas, connectors, and mapping rules stay in Go code.

**Architecture:**

* Plain `net/http` + `html/template`, templates and CSS embedded with `//go:embed`. No Node, no JS bundler, no frontend framework.
* Served from `cmd/nexus` on `NEXUS_WEB_ADDR` (`:8081`) alongside the poll loop — one process, two listeners (UI + webhook receiver).
* Read-mostly: reads workflow/cursor/XID state from `internal/platform` & `internal/idempotency`, mapping functions from `internal/mapping/<system>`, and persisted per-record outcomes from `internal/runs` (`nexus.db` SQLite).

**Screens, in build order:**

1. **`/runs`, `/runs/{id}**` — table of poll/webhook outcomes (`SYNCED`, `SKIPPED_IDEMPOTENT`, `VALIDATION_FAILED`, `TARGET_ERROR`); detail view shows raw source payload -> canonical payload -> target request/response side by side, plus the idempotency key and cursor at the time.
2. **`/` (dashboard)** — connector health (`GET /health` ping for Mock CRM, sandbox status for Salesforce), each workflow's current `updated_since` cursor, recent webhook events, last-run summary, and `Poll Now` / `Reset Cursor` buttons.
3. **`/mapping`** — lists registered canonical schemas (`contact.v1`, `deal.v1`, etc.) and lets you paste/edit a Mock CRM or Salesforce JSON fixture and run it through a mapper (`POST /mapping/preview`) to inspect the canonical payload, target payload, and idempotency key with zero external writes.

**Minimal routes:**

| Method & Path | Purpose |
| --- | --- |
| `GET /` | Dashboard: connector health, cursors, last-run summary |
| `POST /workflows/{id}/poll` | Trigger an immediate poll cycle |
| `POST /workflows/{id}/reset-cursor` | Reset cursor to re-poll and exercise idempotency |
| `GET /runs` | Paginated log of run/record outcomes |
| `GET /runs/{id}` | Raw / canonical / target payloads + error for one record |
| `POST /runs/{id}/replay` | Re-run one record through the current mapper + connector |
| `GET /mapping` | List canonical schemas, load a fixture |
| `POST /mapping/preview` | Dry-run a mapper against pasted/edited JSON — no external writes |
| `POST /webhooks/mockcrm` | Receive async change events from Mock CRM (`WEBHOOK_URL`) |

---

## Running Both Systems Together

```sh
# Terminal 1: start Mock CRM with webhook pointing at Nexus
WEBHOOK_URL=http://localhost:8081/webhooks/mockcrm PORT=8080 API_TOKEN=dev-token go run ./cmd/server

# Terminal 2: start Nexus (poll loop + observability UI at :8081)
MOCKCRM_BASE_URL=http://localhost:8080 MOCKCRM_API_TOKEN=dev-token NEXUS_WEB_ADDR=:8081 go run ./cmd/nexus
```
