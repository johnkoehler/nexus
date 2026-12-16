# Nexus

A lightweight, hands-on iPaaS (Integration Platform as a Service) skeleton in
Go. It polls the sibling **Mock CRM** (`../generic_crm`) for contacts, maps
them through a canonical schema, and idempotently upserts them into
Salesforce (or an offline fixture). See [AGENTS.md](AGENTS.md) for the full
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
Salesforce is optional: with no `NEXUS_SALESFORCE_*` set, writes go to an
in-memory fixture target. All state (cursors, idempotency ledger, run
history) lives in `nexus.db`.

## Try the idempotency exercise

Open the dashboard, click **Poll Now**, then **Reset Cursor** and **Poll Now**
again: `/runs` shows the second pass as `SKIPPED_IDEMPOTENT`.

## Testing

```sh
go test ./...
go vet ./...
```
