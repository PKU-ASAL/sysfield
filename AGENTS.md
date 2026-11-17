# sysfield contributor guide

sysfield contains sysfield-match: a Go modular-monolith competition control plane with PostgreSQL and a React/Vite frontend. Public website and benchmark source live in the independent sysevolve-project-page repository. Legacy identifiers remain only at documented persisted-data and external-protocol boundaries. Sysbox converges environments; WireGuard controls
access; Tetragon owns the canonical observation archive. Read the current
[architecture](docs/architecture.md), [competition model](docs/competition.md)
and [operations](docs/operations.md) before changing their contracts.
Current contributor workflow is documented in [CONTRIBUTING.md](CONTRIBUTING.md).
Important history is summarized in [CHANGELOG](docs/CHANGELOG.md); original
records remain in Git history, not as current operating instructions. Planned work
belongs in [ROADMAP](docs/ROADMAP.md), active work in [ongoing](docs/ongoing/README.md).
After completion, update the guides and CHANGELOG and delete the task document.

## Ownership

- `services/match/internal/core`: pure domain decisions, no I/O. `services/match/internal/app`: use cases and
  narrow ports, no adapter or database-driver imports. `services/match/internal/adapter`:
  HTTP, PostgreSQL and external protocols. `services/match/cmd`: configuration and assembly,
  not business policy.
- `apps/match/src/app`: routing, auth gates and layout. `apps/match/src/features`: business
  pages and requests; platform administration belongs in `features/platform`.
  Preserve primitive APIs in `apps/match/src/components/ui`; maintain the competition theme in `apps/match/src/styles/tokens.css`.
- `services/match/api`: consumer contracts. Every `/v1` route and OpenAPI operation must match
  both ways. `services/match/migrations`: append-only published SQL and checksums.
- `campaigns/scenarios`: immutable scenario bundles, not control-plane code.
  `deploy` owns Compose assets; `scripts` owns operational CLIs.

## Business invariants

Campaigns move `draft → committed → open → closed → archived`; committed freezes general configuration; administrators may change the scenario
roster in committed/open through the durable scenario-change transaction.
Only explicit open permits runtime resource creation. Archiving
preserves history. Only `assignment_cleanup=complete` proves release.

Each Match aggregates ordered Assignment environments: offensive uses one red
team, adversarial one fixed red-blue pairing. Each Assignment has exactly one
Match membership; fixed seats belong to the Match, not to an Assignment.
Offensive observation grants may bind or revoke a blue team independently of
fixed seats. Reauthorize observation access against current Match membership
and its exact Assignment; resolve scoring and resource coordination from Match
red seats, never from
`assignment.team_id` or topology names. Red seats submit current-generation
flags and use attack access. Blue credentials read/export observations only;
an adversarial blue browser seat may request a reset requiring administrator
approval, but cannot directly mutate the environment. Blue defense writes and
writeup scoring are not current capabilities. Awards bind Match, Assignment,
Campaign, red seat and payee team; the caller cannot
choose a payee.

Generation flags derive from assignment, generation and objective key. Creation,
reset and rebuild persist digest-only instances with the generation transition
and event in one transaction. Old values are rejected; an objective earns one
award across generations. Offensive enrollment atomically creates one Match,
its red seat, all ordered Assignment records and flags under the campaign capacity
lock, initially inactive; first red-team login activates up to the configured
parallel limit in scenario order.
Adversarial pairing creation atomically creates its selected environments and
fixed Match seats. Match seats and existing environment memberships cannot be reassigned.
Administrators may append scenario environments to existing Matches through
the campaign scenario-change transaction in committed/open. Retirement must
reject active/activating/resetting/suspending environments, preserve history,
and wait for assignment_cleanup=complete before exact-revision re-import.
Re-import creates a new Assignment/runtime identity; progress and scoring follow
the explicit preserve/restart choice, never reuse old credentials.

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

Local passwords, team tokens and optional OIDC share one internal account and
server-side browser session. A team token lasts only until the campaign closes;
its browser session is scoped to one campaign/team and cannot elevate. Team
invitations are single-use and digest-only, bounded by 24 hours and the campaign
close. Activation issues the token once. Resetting credentials revokes the old
token, its sessions and the team's agent credentials and issues a new invitation;
revoking sessions alone leaves the token redeemable. Suspended accounts cannot
log in through any method.

Every processed flag submission is an append-only audit row; a correct award and
its audit commit in one transaction. Entry-level denials are counted, not written
as business audit rows, and no row stores a plaintext flag. Administrator team
progress is one consistent snapshot per page: checkpoints are scoring
objectives, observer lanes project the paired red seat, and the CSV covers only
the current page. See [submission audit](docs/scoring-and-audit.md#并发提交与审计) and
[team progress](docs/scoring-and-audit.md#管理员队伍进度).

## Runtime and observation

Commit lifecycle state and its event in one PostgreSQL transaction. CAS losers
append nothing; event insertion failure rolls back state and bookkeeping.
Diagnostic events around external I/O do not claim cross-system exactly-once.

Resource execution always uses the durable journal. Apply fixes its revision,
input digest, key, deadline and execution host before submission; rederive
plaintext from trusted assignment/master-key/subnet state. Unknown acceptance
reuses the same key and payload on the same host. A verified failed Apply retains ownership until a newer intent
atomically hands it to cleanup. Never infer release from a standalone 404:
a topology that still exists requires confirmed run completion and authoritative
empty inventory, while an authoritative catalog absence (no workspace, state,
run or placement) is itself the empty inventory and needs no provider work. Worker
count 1–64 changes parallelism only. Claim replay returns the original live
lease to the same agent/claim without extension.

Keep one sysfield-match controller. Every execution host runs its own complete
Sysbox (state, API, host supervisor, agent, one verified image) and shares none
of it with another host. Sysbox knows topologies only; which host a topology
runs on is sysfield's decision, recorded in `runtime_placements` before the
first Apply and never changed. Send every later operation for that topology to
that host alone. Never guess a placement: with several hosts an unrecorded
topology is an error, absent only when every host's catalog says so, and a
recorded host missing from the registry is an error, not a redirect. A single
unregistered Sysbox is the one host named `local`. See
[workers](docs/distributed-runtime.md#worker-宿主).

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
- `make build`, `make check`, `make test-unit` and
  `python3 -m pytest tests/python tests/e2e/unit -q` cover distinct layers.
  `make test-db` uses disposable PostgreSQL; skipped integration tests are not
  successful database verification. `pnpm --filter @sysfield/match test:browser` uses a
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

## Applications and shared presentation

- `apps/match`: authenticated competition and administration UI, mounted at `/`.
- `services/match`: existing single Go module. Root Go module holds scenario build inputs and test helpers; `go.work` connects them.
- `apps/match/src/components/ui` and `apps/match/src/styles/tokens.css`: locally owned competition primitives and theme. Import through `@/components/ui/*`; no public-site package or sibling checkout dependency.
- Public website, Benchmark, site shell and their browser tests belong to sysevolve-project-page. Do not restore public-site build steps to this repository.
- Current documentation starts at `docs/README.md`; historical reports retain their original baseline.
