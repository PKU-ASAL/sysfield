# CyberField contributor guide

CyberField is a competition control plane: campaigns, teams, immutable scenario
revisions, assignment environments, access credentials, scoring and observation.
It is a Go modular monolith with PostgreSQL and a React 18 / Vite 5 frontend.
Sysbox converges topology resources; WireGuard provides isolated access;
Prometheus and Loki provide metrics and logs. This is not a form builder.

## Layout and ownership

- `cmd/`: service configuration and dependency assembly. Keep business policy out
  of entrypoints.
- `internal/core/`: pure domain decisions and invariants, no I/O.
- `internal/app/`: application services and their narrow ports. No adapter or
  database-driver imports. Shared application contracts must be explicitly
  allowed by architecture tests.
- `internal/adapter/`: HTTP, PostgreSQL, Sysbox, WireGuard and authentication
  implementations. HTTP uses application contracts, not PostgreSQL row types.
- `web/src/app/`: router, auth gates, navigation and layout.
- `web/src/features/`: business pages, requests and feature state. Platform
  administration belongs in `features/platform`.
- `web/src/components/ui/`: shadcn/Base UI primitives. Preserve primitive APIs.
- `api/`: HTTP consumer contracts. `/v1` route declarations and OpenAPI operations
  must match in both directions.
- `migrations/`: embedded append-only SQL migrations. Never edit a published
  migration or replace its checksum.
- `campaigns/scenarios/`: scenario bundles, not control-plane application code.
- `deploy/`: Compose and deployment assets. `scripts/` owns operational CLI tools.
- `tests/`: architecture, contract, Python and real E2E tests. Go unit tests live
  alongside the packages they exercise; browser tests live in `web/tests`.

## Lifecycle and persistence

Keep domain decisions pure and put transaction boundaries around real invariants.
Campaigns transition draft → committed → open → closed → archived. Committed
freezes configuration; explicit open enables runtime resource creation.

Switching assignments is an application use case. In one transaction, switch the
active assignment, persist old lease revocation and invalidate old packages.
Reuse the existing revoked-but-not-deregistered queue for retries. Successful
state change does not imply the data plane has already confirmed peer deletion.
Never release an address before confirmed deregistration.

Suspension preserves generation and subnet. Reactivating a ready assignment
clears its old runtime result; failed assignments require explicit reset.
Durable pending suspension must finish before an environment can be recreated,
including after cancellation or restart. Duplicate activation must not extend
its readiness deadline. Archiving must not be undone by activation.

Commit lifecycle state and its event in the same PostgreSQL transaction. CAS
losers must not append events, and failed event inserts must roll back state and
resource bookkeeping. Diagnostic events around external I/O have different
semantics; do not claim cross-system exactly-once delivery.

Migrations 006, 007 and 008 are append-only: business/suspension intent
revisions, the destroy journal, then durable Apply admission. Never rewrite an
older migration or its checksum when extending the operation protocol.
Apply records revision, input digest and a fixed deadline before submission;
plaintext inputs are re-derived from trusted assignment/master-key/subnet state.
Unknown acceptance reuses the same operation key and payload. Verified failed
Apply retains ownership until a newer business intent atomically hands it to
cleanup. A transport error never authorizes a new generation or operation key.
Only confirmed run completion and authoritative empty inventory authorize
metadata cleanup. Never infer released resources from a standalone 404.

Resource execution always uses the durable journal and shared campaign/team
coordination. Worker count 1–64 changes only parallelism. There is no execution
mode selector, synchronous compatibility executor or fallback protocol.
Startup checks Sysbox capabilities before database connection, including durable
Apply and claim replay. API and agent must use the same verified image.

Both CyberField and Sysbox API remain single-instance services. Use explicit
inner ports inside an owned scope; coordination is non-reentrant. Detached
cleanup or terminal writes need bounded contexts. Claim replay returns the
original live lease to the same agent/claim without extending it. Sensitive
input recovery uses one fixed agent-connected API endpoint.

Operational recovery uses the same compatible release with fewer workers and
intact journal ownership. Never delete journal or migration rows to enable an
older binary. Runtime metrics have bounded intent/status labels; IDs, inputs
and error strings must not become metric labels.

## Observation source and consumers

The pinned Tetragon integration is the sole writer of the canonical
`campaigns/observations` archive. The archive listener filters confirmed unrelated identities before its queue
using a bounded immutable asynchronous Docker snapshot. Unknown, expired, shared
namespace and host-PID identities retain final attribution; no queue-path I/O.
Filter trustworthy subject ownership before storage; never persist unclassified host payloads. Use the real protobuf field
`process.ns.pid.inum`. A short Docker ID is not independent ownership proof:
positive aliases require verified full ID and matching Docker init namespace,
with bounded lifetime and count. Transient lookup failures are not absence.

Build the sensor from `integrations/tetragon` using the pinned upstream source
checksum and runtime digest. It embeds the canonical observationarchive and
observationsource packages; do not introduce a divergent WAL or second capture
implementation. Capture health requires actual perf-reader readiness in addition
to internal subscription and writer availability.

`cyberfield-obs` and process-exporter read committed manifests from read-only
mounts. Loki cursors live under `observation-consumers/loki`; exporter process
state and its cursor share one durable snapshot in its state volume. Historical
sidecar progress may be imported read-only; no legacy live capture path ships.
Consumers must complete manifest directory sync before using a visible watermark.

Backups include campaigns/archive/ownership metadata, observation-consumers,
exporter state, databases, Sysbox home and configured service identities. Never
reset production cursors for a recovery test. Delivery starts at source archive
commit: sensor downtime, kernel/listener overflow and precommit failures can lose
events. Pressure evidence must preserve failed stages and actual loss counters;
collector-stop recovery is not proof of arbitrary-load zero loss.

Archive export uses application ports and the separate
`observationexportarchive` reader; keep the sensor-embedded `observationarchive`
package independent of application contracts. Authorize every export chunk
against the current assignment generation. Bind signed continuations to the
committed manifest prefix and segment/byte offset, never caller-supplied paths.
Only a fully received checkpoint confirms a chunk; its `complete` flag describes
the whole snapshot. Errors or disconnected streams must not emit successful
completion. Freeze watermarks across continuations and reject missing, truncated
or unsupported evidence rather than exporting a fabricated empty result.

## Frontend and contracts

Use the existing cookie/CSRF API client and `useResource` identity boundaries.
An old response must not replace data for a newly selected assignment/campaign.
Render explicit loading, empty and failed states; a failed read is not an empty
resource inventory. Avoid duplicate feature requests and keep business logic
out of router components.

Use strict TypeScript, Hooks dependency checks and repository formatting tools.
Fix stale dependencies instead of suppressing them. Keep mechanical formatting
separate from behavior changes. UI primitives are third-party-derived code;
feature architecture rules apply to application code, not primitive internals.

When adding/changing an API, update the OpenAPI operation, its schemas and
consumer tests. Do not add nonliteral route registration that silently evades
the route inventory check. Preserve authorization and wire behavior when moving
DTOs between packages.

## Development and validation

- `make build`: Go plus TypeScript/Vite build (`npm --prefix web ci` first).
- `make check`: Go vet and frontend lint, format and type checks.
- `make fmt`: Go and frontend formatting.
- `go test ./... -count=1`: unit, architecture and contract tests.
- `make test-db`: disposable PostgreSQL integration instance, automatically
  removed afterwards. Never point integration tests at production data.
- `make test-integration CYBERFIELD_TEST_DATABASE_URL=...`: explicit disposable
  database only. Without that variable, repository tests skip; skipping is not
  successful integration verification.
- `python3 -m pytest tests/python tests/e2e/unit -q`: CLI/harness unit tests.
- `npm --prefix web run test:browser`: production-preview Playwright tests.
- `make test SUITE=e2e-flow`, `e2e-access`, `e2e-observability`, `e2e-recovery`:
  real Docker/Sysbox/WireGuard paths. Serialize these on a host because the data
  plane and sensor stack cannot run concurrently. Use isolated labelled stacks.
- `make test SUITE=e2e-resource-execution`: concurrency and
  Sysbox API restart acceptance. Supply a verified `SYSBOX_IMAGE` and at least
  2 workers through `E2E_RESOURCE_WORKERS` (default 4). The target explicitly sets
  worker count; run serially on an idle isolated host. It
  pauses only its own controller to observe rehydration.
- VM validation is separately configured; browser mocks do not prove Firecracker
  runtime behavior.

Before a bug fix, demonstrate the failure; then verify the repaired behavior.
Run focused tests before full affected suites. Check new concurrent code with
`go test -race`. Keep database fault injection inside disposable test fixtures.

## Git, review and operations

This repository uses Gitea/Forgejo at git.pku.edu.cn and `.gitea/workflows`, not
GitHub Actions. Use independent branches/worktrees for parallel changes. Assign
shared files a single owner; merge dependency PRs before rebasing their consumers.
Every PR describes the problem, final behavior, validation and material limits.
Do not bypass branch protection or failing required checks.

Never print secrets from environment/config files. Deployment credentials are
not test fixtures. Never run cleanup/reset against an unidentified instance.
Archiving preserves historical results and events; only completed cleanup proves
that runtime resources were released.

Authoritative background: `docs/architecture.md`, `docs/operations.md`,
`docs/design/api-security.md`, and `docs/operations/state-and-recovery.md`.

Planned competition-model evolution (not current runtime behavior):
`docs/design/2026-10-09-competition-modes-and-observation.md`,
`docs/design/2026-10-09-competition-implementation-review.md`, and
`docs/superpowers/plans/2026-10-09-competition-modes-reset-vm-observation.md`.
Follow the revised dependency order in the plan. Match/seat ownership changes
use clean test state; there are no production competitions requiring old-model
backfill or dual runtime compatibility. Retire old instances through confirmed
cleanup, preserve scenario bundles and Sysbox contracts, and remove superseded
fields, routes and derivation paths. Within the new model, admitted operation
keys and payloads remain immutable across recovery. Enable shared matches only after authorization, scoring,
access and coordination agree on the same trusted seat and target identity.

Generation flags use the sole generation-v1 derivation: assignment, generation and
objective key, with unambiguous HMAC encoding. Initial creation, reset and rebuild
persist digest-only flag_instances. A generation transition and its instances/event
commit together. Submission and administrative flag lookup accept only the current
generation; award uniqueness never includes generation. Apply recovery uses the
journal generation, not the latest assignment generation. Migration 009 requires
clean test state; never bypass it by deleting old journal/flag rows in a live instance.

New offensive enrollment persists each Assignment, finalized Match, red seat and
flag instances in one transaction. Match/Seat updates and late seat insertion are
forbidden after finalization. Enrollment capacity is checked under the campaign
row lock, not from an application count snapshot. Migration 010 requires empty
assignment state; shared-mode runtime authorization is not enabled by this schema.

Resource coordination uses finalized Match participant sets (one red and optional
blue), acquired atomically. Do not infer participants from assignments.team_id or
topology names. Missing finalized scope fails closed. Runtime scheduling leaves
overlapping participant sets queued without occupying workers. Assignment switches
own the campaign scope exclusively and use explicit inner revocation ports; the
SQL campaign lock is NO KEY UPDATE to avoid FK KEY SHARE deadlocks with token
issuance. Switches protect all participant active slots regardless of seat role.

Flag submission, solve progress and contestant agent credentials resolve the
finalized red seat independently of the environment naming team. Awards bind
Match, Assignment, Campaign, red seat and payee team with foreign keys. There is
no alternate Award entry accepting a caller-selected payee. Migration 011 rejects
existing unbound awards; do not fabricate historical seat ownership.

Observation read/export actions are blue-seat capabilities. A finalized red seat can
submit current-generation flags and use attack-scoped credentials, but cannot read
observations. Blue credentials are read/export-only and cannot submit flags, mutate
resources or obtain management packages. Resolve seat identity from Match/MatchSeat;
do not grant capabilities from assignment.team_id or generic EnvironmentRead.

Reset uses only durable request admission/approval/recovery, never synchronous
ResetWithKey fallback. Require an idempotency key and reason; recheck stored seat,
membership and administrator role. Policy freezes at commit; zero quota disables
player requests. The running request persists an inactive suspension/revocation
fence and reserves participant slots until cutover/rebuilding completes. Advance
only after exact journal-confirmed suspension and all peers deregistered. Persist
generation, flags, history and request checkpoint in the same transaction. Mark
success only on ready. Persist attempt rotation before external I/O so failed
requests cannot starve healthy work. Keep admission/approval separate from actual
Sysbox execution; only the existing journal performs resource operations.
