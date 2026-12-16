# Nexus

A lightweight, hands-on iPaaS (Integration Platform as a Service) skeleton in
Go. It polls the sibling **Mock CRM** (`../generic_crm`) for contacts, maps
them through a canonical schema, and idempotently upserts them into
Salesforce and the sibling **SAPling** (`../SAPling`) (or offline
fixtures). See [AGENTS.md](AGENTS.md) for the full
architecture and scope.

## Running both systems

```sh
# Terminal 1: Mock CRM (in ../generic_crm)
PORT=8080 API_TOKEN=dev-token go run ./cmd/server

# Terminal 2: Nexus
cp .env.example .env     # then edit; MOCKCRM_API_TOKEN must match
go run ./cmd/nexus       # UI at http://localhost:8081 (auto-poll is off per workflow until toggled on)
```

`.env` is loaded on startup and gitignored; a shell-exported value wins.
Salesforce and the ERP are each optional: with no `NEXUS_SALESFORCE_*` /
`SAPLING_*` set (both of a pair or neither), writes go to an in-memory
fixture target. For a live ERP: `PORT=8100 API_KEY=dev-key go run ./cmd/server`
in `../SAPling`, then set `SAPLING_BASE_URL=http://localhost:8100` and
`SAPLING_API_KEY=dev-key`. All state (cursors, idempotency ledger, run
history) lives in `nexus.db`.

## Workflows

IDs are `<target system>/<flow>` and each has its own cursor, ledger entries and
auto-poll switch:

| Workflow | Does |
|---|---|
| `salesforce/sync_contacts` | Mock CRM contacts -> Salesforce Contact |
| `sapling/sync_contacts` | Mock CRM contacts -> ERP Customer (name = company, `externalRef` = `mockcrm:<id>`) |
| `fanout/sync_contacts` | One poll, one mapping, writes to both targets |
| `salesforce/sync_leads`, `salesforce/sync_deals` | Leads and Deals -> Salesforce |

An existing `nexus.db` is migrated in place from the old `sync-*` IDs on start.

## Try the idempotency exercise

Open the dashboard, click **Poll Now**, then **Reset Cursor** and **Poll Now**
again: `/runs` shows the second pass as `SKIPPED_IDEMPOTENT`.

## Testing

```sh
go test ./...
go vet ./...
```
