# services/match agent notes

Read the root [AGENTS.md](../../AGENTS.md) first, then the
[subsystem map](../../docs/agents/subsystems.md) and the owning guide for the
behavior you change. This file adds local navigation only.

## Layers

| Path | May contain | Must not contain |
| --- | --- | --- |
| `internal/core` | pure decisions, invariants, value types | I/O, database, HTTP, filesystem |
| `internal/app` | use cases, ports, orchestration | adapter/database-driver imports, HTTP handling details |
| `internal/adapter` | HTTP, PostgreSQL, Sysbox/WireGuard/observation protocols | business policy |
| `cmd` | configuration and assembly | business rules |
| `api` | OpenAPI and consumer contracts | undocumented routes or shapes |
| `migrations` | append-only SQL with fixed checksums | edits to published SQL |

## Runtime rules that are easy to get wrong

- Journal the intent before external I/O. Unknown acceptance keeps the same
  key and payload; never retry with a new key or force.
- Release needs a matching Run completion plus authoritative empty inventory,
  or authoritative catalog absence. A standalone 404 is not release evidence.
- A failed Apply/Destroy must close its Run and produce a host stop receipt.
  Archive may abandon a never-admitted apply only on catalog absence.
- Preserve the runtime `error_class`; `error_code` is diagnostic and does not
  authorize an action.
- A worker's admission refusal is retryable scheduling, not a payload
  conflict. Only the same idempotency key bound to a different request is a
  payload conflict.
- Placement is recorded before the first Apply and never changed; never guess a
  worker, and never re-place on a capacity refusal.
- State + event + bookkeeping commit in one transaction. CAS losers append
  nothing.
- Generated flags, team tokens and agent credentials follow the digest-only /
  one-time-display rules; keep them out of logs and evidence.

## Contracts and migrations

- Every `/v1` route and OpenAPI operation must match in both directions.
  Update `api/sysfield.v1.yaml` and consumer/contract tests with the code.
- Migrations are append-only. Never edit a published file or checksum; recovery
  uses a compatible binary and an intact journal.
- Cross-boundary vocabulary changes also update `docs/concepts/boundaries.md`, the
  compatibility manifest and the architecture tests.

## Focused verification

```sh
cd services/match
go test ./internal/core/... ./internal/app/...
go test -race ./internal/app/reconcile/...   # concurrent changes
go vet ./...
go test ./...                                # full Go unit layer
```

Database behavior: `make test-db` from the repository root (disposable
PostgreSQL; skipped integration tests do not count). Real Sysbox/WireGuard
behavior belongs to the E2E suites, not these unit tests.

## Where a change goes

- A pure rule or invariant: `internal/core`, with table-driven tests.
- A use case or a new external capability: `internal/app` plus a narrow port.
- A protocol, database or provider detail: `internal/adapter`, with a contract
  test or a disposable-database test.
- A new lifecycle or failure class: journal/store transition tests first, then
  the affected real suite listed in the subsystem map.
