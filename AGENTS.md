# CyberField contributor guide

CyberField is a Go modular-monolith competition control plane with PostgreSQL
and a React/Vite frontend. Sysbox converges environments; WireGuard controls
access; Tetragon owns the canonical observation archive. Read the current
[architecture](docs/architecture.md), [competition model](docs/competition.md)
and [operations](docs/operations.md) before changing their contracts.
Historical proposals live only in [docs/archive](docs/archive/README.md).

## Ownership

- `internal/core`: pure domain decisions, no I/O. `internal/app`: use cases and
  narrow ports, no adapter or database-driver imports. `internal/adapter`:
  HTTP, PostgreSQL and external protocols. `cmd`: configuration and assembly,
  not business policy.
- `web/src/app`: routing, auth gates and layout. `web/src/features`: business
  pages and requests; platform administration belongs in `features/platform`.
  Preserve `web/src/components/ui` primitive APIs.
- `api`: consumer contracts. Every `/v1` route and OpenAPI operation must match
  both ways. `migrations`: append-only published SQL and checksums.
- `campaigns/scenarios`: immutable scenario bundles, not control-plane code.
  `deploy` owns Compose assets; `scripts` owns operational CLIs.

## Business invariants

Campaigns move `draft → committed → open → closed → archived`; committed freezes
configuration, and only explicit open creates runtime resources. Archiving
preserves history. Only `assignment_cleanup=complete` proves release.

The administrator-facing Match aggregates ordered Assignment environments:
offensive uses one red team, adversarial one fixed red-blue pairing. Each
Assignment retains an immutable per-environment Match/Seat record for scoring,
reset and history. Offensive Match observation grants may bind or revoke a
blue team without changing finalized seats. Reauthorize observation access
against the current aggregate and its exact Assignment membership; resolve
scoring and resource coordination from immutable red seats, never from
`assignment.team_id` or topology names. Red seats submit current-generation
flags and use attack access. Blue credentials read/export observations only;
an adversarial blue browser seat may request a reset requiring administrator
approval, but cannot directly mutate the environment. Blue defense writes and
writeup scoring are not current capabilities. Awards bind the per-environment
record, Assignment, Campaign, red seat and payee team; the caller cannot
choose a payee.

Generation flags derive from assignment, generation and objective key. Creation,
reset and rebuild persist digest-only instances with the generation transition
and event in one transaction. Old values are rejected; an objective earns one
award across generations. Offensive enrollment atomically creates all ordered
Assignment records, finalized red seats and flags under the campaign capacity
lock, initially inactive; first red-team login activates up to the configured
parallel limit in scenario order.
Adversarial pairing creation atomically creates its selected environments and
fixed seats. Finalized per-environment seats cannot be changed or added late.

Assignment switches atomically change all participant active slots, persist old
lease revocation and invalidate old packages. Data-plane deletion may follow
asynchronously through the durable revoked queue. Never reuse an address before
confirmed peer deregistration. Suspension preserves generation/subnet and must
finish before recreation; duplicate activation does not extend readiness.
Failed assignments need explicit reset. Archiving cannot be undone by activation.

Reset is a durable request with reason and idempotency key, separate admission,
approval and execution. Recheck stored seat, membership and administrator role;
zero quota disables player requests. Running reset fences access and reserves
participant slots. Advance only after exact journal-confirmed suspension and
all peers deregistered. Commit generation, flags, history, checkpoint and event
atomically; succeed only when ready. No synchronous reset fallback.

## Runtime and observation

Commit lifecycle state and its event in one PostgreSQL transaction. CAS losers
append nothing; event insertion failure rolls back state and bookkeeping.
Diagnostic events around external I/O do not claim cross-system exactly-once.

Resource execution always uses the durable journal. Apply fixes its revision,
input digest, key and deadline before submission; rederive plaintext from
trusted assignment/master-key/subnet state. Unknown acceptance reuses the same
key and payload. A verified failed Apply retains ownership until a newer intent
atomically hands it to cleanup. Never infer release from a standalone 404:
require confirmed run completion and authoritative empty inventory. Worker
count 1–64 changes parallelism only. Keep one CyberField controller and one
agent-connected Sysbox API; API/agent use the same verified image. Claim replay
returns the original live lease to the same agent/claim without extension.

The pinned Tetragon integration is the sole writer of `campaigns/observations`.
Use its embedded canonical source/archive packages, not another WAL or live
capture path. Filter confirmed unrelated Docker identities before the queue
using bounded immutable snapshots, with no queue-path I/O. Unknown, shared,
host-PID and transient failures retain final attribution; never store
unclassified host payloads. Use `process.ns.pid.inum`; a short Docker ID needs
verified full-ID and init-namespace evidence. Source health requires actual
perf-reader readiness.

Consumers read committed manifests from read-only mounts. Loki cursors live in
`observation-consumers/loki`; process state and cursor share one durable
snapshot. Backups include the archive/ownership, both consumers, databases,
Sysbox home and service identities. Never reset production cursors for a test.
Delivery begins at source commit: sensor downtime, overflow and precommit
failure may lose events. Preserve actual loss counts in pressure evidence.

Observation read/export belongs to the current adversarial blue seat or
offensive Match observer. Reauthorize every export
chunk against the current assignment generation. Bind continuations to the
committed manifest prefix and segment/byte offset, never caller paths. Only a
fully received checkpoint confirms a chunk; `complete` covers the whole
snapshot. Missing/truncated evidence and interrupted streams are errors, not
successful empty results. See the [observation contract](docs/architecture.md#观测归档).

## Frontend and contracts

Use the existing cookie/CSRF client and `useResource` identity boundaries;
stale responses must not replace newly selected campaign/assignment data.
Render loading, empty and failed states separately. Keep business logic out of
router components and avoid duplicate feature requests. Use strict TypeScript,
Hooks dependency checks and repository formatting; fix stale dependencies
instead of suppressing them. Update OpenAPI schemas and consumer tests for any
API change. Do not hide new routes behind nonliteral registration.

## Verification and operations

- Run focused tests before affected suites; demonstrate a bug before fixing it.
  New concurrent code needs `go test -race`.
- `make build`, `make check`, `go test ./... -count=1` and
  `python3 -m pytest tests/python tests/e2e/unit -q` cover distinct layers.
  `make test-db` uses disposable PostgreSQL; skipped integration tests are not
  successful database verification. `npm --prefix web run test:browser` uses a
  production preview, not real Sysbox or Firecracker.
- Real Docker/Sysbox/WireGuard/Tetragon E2E suites must run serially on an idle
  isolated host with a verified `SYSBOX_IMAGE`; resource execution requires at
  least two workers. Never aim tests or cleanup at an unidentified instance.
- Keep secrets out of logs, repositories, scenario bundles and test artifacts.
  Use the compatible release and intact journal for recovery; never delete
  migration/journal rows to enable an older binary.
- This repository uses Gitea/Forgejo and `.gitea/workflows`. Do not bypass
  branch protection or required checks. Describe the problem, final behavior,
  validation and material limits in each PR.
