# iPaaS Concepts & Open Questions

A working notebook, not a spec. The point is to have one place to park the
architectural questions that come up while building Nexus, so they don't
get lost once the immediate task is done. Expect this to be messy and to
change as understanding improves — reword, delete, or restructure freely.

Each section: what the concept means (as best understood today), how it
shows up (or deliberately doesn't) in Nexus, and the open questions worth
chewing on.

---

## 1. Connectors vs. adapters

**Working definition:** a *connector* is the full integration surface for
one external system — auth, the raw request/response shapes, pagination,
rate limits, whatever that system's API demands. An *adapter*, in a lot of
the older integration literature (and tools like MuleSoft/Boomi), is a
narrower thing: a transport/protocol-level translation (a "JDBC adapter,"
a "SOAP adapter") that a connector might use internally. In casual usage
the two words get used interchangeably — part of the open question is
whether that distinction is actually load-bearing or just vendor dialect.

**In Nexus today:** `internal/connectors/salesforce` and
`internal/connectors/gencrm` are thin — they know the URL shape and auth
header, decode JSON, and that's it. They don't yet do pagination, token
refresh, rate-limit backoff, or schema discovery (Salesforce's `describe`
calls), all of which a "real" connector in a production iPaaS would own.

**Open questions:**
- Is "adapter" a sub-component inside a connector (transport-level), or
  just a looser synonym different vendors use for the same thing?
- Should a connector expose a capability-discovery interface ("what
  fields/objects does this system have right now") to support more
  generic mapping later — or is that explicitly out of scope here?
- How should a connector manage its own auth lifecycle (OAuth refresh)
  without turning into a stateful service in its own right?
- At what point does a connector stop being "the Salesforce client for
  this one workflow" and become a genuinely reusable, standalone thing?

---

## 2. Domain-scoped canonical schemas

**Working definition:** instead of one giant `CanonicalEverything` model
that every connector maps into, scope canonical schemas tightly to a
domain and version — `crm.contact.v1`, `crm.account.v1` — containing only
what today's workflows actually need. This is basically the "canonical
data model" idea from classic ESB/EIP literature, but deliberately kept
narrow instead of growing into a lowest-common-denominator superset — more
like applying bounded contexts (DDD) to integration schemas.

**In Nexus today:** `internal/schemas/crm.Contact` is the one canonical
schema actually wired into a workflow. It's intentionally small —
first/last name, email, phone, a source/external ID, one timestamp — not
an attempt to model "everything a contact could be."

**Open questions:**
- When two workflows need overlapping-but-not-identical views of
  "Contact," do you fork schemas (`crm.contact.v1` vs. `billing.contact.v1`)
  or share one schema with optional fields? Where's the line?
- How do schemas get *discovered* rather than hardcoded — does the
  Mapping Lab eventually need a registry it can list, instead of knowing
  about `crm.Contact` by import?
- What's the actual migration story when `crm.contact.v1` needs a
  breaking change and multiple mappers already depend on it? Does v2 live
  alongside v1, or does everything move together?
- Should validation (`Contact.Validate()`) live on the canonical struct
  itself, or be pluggable/configurable per workflow? Right now it's
  baked in — is that a simplification or a constraint?

---

## 3. Workflows, and generic workflow-building via a UI canvas

**Working definition:** a workflow is the orchestration of poll → map →
push (or more generally, trigger → steps → effects). The spectrum runs
from "a few hardcoded structs in code" (where Nexus is today) all the way
to "a visual canvas where a non-engineer drags connectors and wires up
field mappings" (Zapier, Workato, Boomi, MuleSoft). The far end needs a
real generic workflow *engine*: a step/task abstraction, some kind of
execution graph, a declarative mapping expression language, and persisted
workflow *definitions* — not workflow code.

**In Nexus today:** `SyncContactsWorkflow` is one hardcoded Go struct
doing one fixed sequence. `AGENTS.md` deliberately rules out building a
visual canvas or generic workflow engine — that's a different, much
bigger project. Still worth understanding the shape of that bigger
project, even while not building it.

**Open questions:**
- What's the smallest "generic step" abstraction that would let a 3rd or
  4th workflow get added via config instead of a new Go type each time?
- If mapping became declarative/config-driven (instead of a Go function
  like `FromSalesforce`), how do you keep mapping "deterministic and
  testable" — a principle this project already leans on — once the logic
  is data instead of code?
- How do real engines handle branching, retries, and fan-out/fan-in
  generically, without every workflow author reinventing error handling?
- Is a workflow a static graph authored once, or something that can be
  edited and hot-reloaded without restarting the whole service? What
  does that imply for in-flight runs?

---

## 4. Persistence: what an iPaaS persists vs. a typical microservice

**Working definition:** a typical microservice mostly persists *business
truth* — the Orders service's database is the only place "the order"
really lives. An iPaaS's persistence is a different shape almost
entirely:

- **Metadata / definitions** — canonical schema contracts and their
  versions, which connectors/integrations are registered and how they're
  configured, workflow definitions if they're user-authorable. This is
  control-plane data, not business data.
- **Execution state** — cursors/watermarks, idempotency ledgers, run
  history and per-record outcomes, retry/backoff state. This describes
  *the act of syncing*, not the thing being synced.
- **Business data** — usually *not* owned by the iPaaS at all. Salesforce
  owns the Contact; the Generic CRM owns its own Contact. The iPaaS is
  the pipe, not the source of truth, and only persists just enough to
  make the sync reliable.

**In Nexus today:** `internal/platform` (cursor), `internal/idempotency`
(ledger), and `internal/runs` (execution history) are all execution-state
stores. There is deliberately no "Contacts table" anywhere in Nexus —
that's the point. The two CRMs remain the source of truth; Nexus only
remembers enough about its own syncing to not duplicate or lose work.

**Open questions:**
- If Nexus ever needs to reconcile conflicting edits made in both systems
  at once, does it have to start caching business data locally to detect
  the conflict — and does that quietly turn it into a partial source of
  truth, breaking the principle above?
- Where would connector/integration configs live if there were many
  tenants or environments later (today: just env vars)? A dedicated
  "connections" store, presumably — what would that need to hold beyond
  base URL + credentials?
- If workflows become user-authored, workflow *definitions* need their
  own persistence and versioning, separate from the execution state of
  each run. How do those two stores typically relate in a real iPaaS
  schema — one workflow definition, many run histories?
- How long should execution-state data (run history, cursors) actually
  be retained? Does that retention policy look anything like a typical
  microservice's audit log, or is it a different concern entirely?

---

## Other threads worth pulling on later

Lighter touch, one-liners for things that came up adjacent to the above
and are worth their own section eventually:

- **Polling vs. webhooks** — Nexus polls; webhooks invert the persistence
  question (you're reacting to a push, not managing a cursor) but add
  delivery/ordering/retry guarantees of their own.
- **Multi-tenancy** — everything above assumes one tenant, one set of
  credentials. Real iPaaS platforms isolate connections/schemas/workflows
  per tenant — what actually changes architecturally when that's added?
- **Observability vs. control plane** — the web UI built here is
  read-mostly observability. A real platform usually also needs an
  *admin* control plane (who can configure what) — different concern
  from either "execution state" or "business data" above.
- **Eventual consistency / reconciliation** — polling with a cursor is
  inherently eventually-consistent; what does "the sync is caught up"
  even mean when both systems keep changing underneath you?
