# sysfield agent guide

sysfield-match is a single-instance competition control plane (Go modular
monolith, PostgreSQL, React/Vite). Every execution host runs its own complete
Sysbox instance; sysfield decides what should exist, Sysbox reports what does.
WireGuard controls access; Tetragon owns the canonical observation archive.
The public site and benchmark live in the separate `sysevolve-project-page`
repository.

This file is a router, not a specification. Read the owning reference before
changing a subsystem; update that reference in the same PR.

## Start here

| Changing | Read first |
| --- | --- |
| System shape, state ownership, module boundaries | [architecture](docs/concepts/architecture.md) |
| The sysfield ↔ Sysbox contract, verbs, release evidence | [boundaries](docs/concepts/boundaries.md) |
| Campaign, Match, Assignment, seats, enrollment, admin flow | [competition](docs/concepts/competition-model.md) |
| Submissions, audit, A/B boards, scoring policy | [scoring-and-audit](docs/concepts/scoring-and-audit.md) |
| Scenario bundles, visibility, preflight | [scenarios](docs/guides/scenarios.md) |
| Install, config, upgrade, migration, private inputs | [single-host start](docs/get-started/single-host.md), [deployment](docs/guides/deploy.md), [configuration](docs/reference/configuration.md), [upgrade](docs/guides/upgrade.md) |
| Three-server deployment (1 control plane + 2 Sysbox workers) | [three-server guide](docs/get-started/distributed.md) |
| Day-2 operations, diagnosis, stuck contract, backup | [operations](docs/guides/run-a-competition.md), [stuck environments](docs/runbooks/stuck-environments.md), [resource shortage](docs/runbooks/resource-shortage.md), [backup](docs/guides/backup-restore.md) |
| Multiple workers, placement, gateways, subnet inventory | [distributed-runtime](docs/concepts/workers-and-placement.md), [managing workers](docs/guides/workers.md) |
| Observation storage, authorization, export | [observation](docs/concepts/observation.md) |
| Detection service, scorer, B-board deductions | [detection](docs/concepts/detection.md), [deploy/detector](deploy/detector/README.md), [blue-team contract](docs/reference/blue-team-penalty-contract.md) |
| Verification layers, real-stack rules, cleanup | [testing](tests/README.md), [E2E map](tests/e2e/README.md) |
| CI evidence, workflow triggers, runner operation | [CI](tests/ci/README.md) |
| A production incident and its regression | [incidents](docs/project/incidents/README.md) |

## Two authorities

1. **Intent and eligibility live in sysfield.** Campaigns, matches, assignments,
   seats, flags, awards, accounts and authorization. Never put them into Sysbox.
2. **Effect truth lives on the worker.** Only the worker's Sysbox can say what
   exists, whether it can be changed safely, and whether release is proven.
   Never infer it from a cache, a lone 404 or a stale record.
3. **Unknown stays unknown.** Across the boundary, "outcome unknown" is neither
   success nor failure. Retry the same key, observe, or recover.
4. **One controller, one Sysbox per worker.** sysfield-match runs one
   controller; each execution host runs one complete Sysbox. A placement is
   decided once, recorded, and never changed.

## Non-negotiables

Each line links to its owning guide. Do not restate these rules in new places.

- Campaigns move `draft → committed → open → closed → archived`; only `open`
  permits runtime creation; archiving preserves history. See [competition](docs/concepts/competition-model.md).
- One Assignment belongs to exactly one Match; seats belong to the Match;
  awards bind Match, Assignment, Campaign, red seat and payee team. See
  [competition](docs/concepts/competition-model.md).
- Assignment switches atomically update active slots, revoke old leases and
  invalidate old packages; never reuse an address before confirmed peer
  deregistration. See [architecture](docs/concepts/architecture.md).
- Reset is a durable request with admission, approval and execution; no
  synchronous fallback; commit generation/flags/checkpoint/event atomically.
  See [competition](docs/concepts/competition-model.md).
- Team tokens, sessions, invitations and agent credentials never elevate or
  outlive their campaign/team scope. See [competition](docs/concepts/competition-model.md).
- Every processed flag submission is append-only audit; a correct award and its
  audit commit together; no row stores a plaintext flag. See
  [scoring-and-audit](docs/concepts/scoring-and-audit.md).
- Journal the business intent before external I/O. Unknown acceptance reuses
  the same key and payload; release is proven only by matching run completion
  and authoritative empty inventory, or by authoritative catalog absence. See
  [boundaries](docs/concepts/boundaries.md).
- A topology's worker is recorded before its first Apply and never changed;
  never guess a placement. See [distributed-runtime](docs/concepts/workers-and-placement.md).
- Tetragon is the sole writer of the canonical archive; consumers read
  committed prefixes; every export chunk is reauthorized against the current
  assignment generation. See [observation](docs/concepts/observation.md).
- Frontend requests go through the cookie/CSRF client and `useResource`;
  loading, empty and failed states are distinct; business logic stays out of
  router components. See [frontend](docs/development/frontend.md).
- Real Docker/Sysbox/WireGuard/Tetragon suites run serially on an identified,
  idle host. Skipped or interrupted checks are not passes. See
  [testing](tests/README.md).
- Keep secrets out of logs, repositories, scenario bundles and test artifacts.

## Before changing a subsystem

1. Open the [subsystem map](docs/agents/subsystems.md) and follow the owning
   reference plus its source links.
2. If the change alters a responsibility, interface, state transition,
   compatibility rule or failure behavior, update the owning reference in the
   same PR. A refactor that preserves the contract needs no prose change.
3. Describe the semantic change in the PR: trigger, before/after behavior,
   affected contract, and the test or runtime evidence. See
   [agent docs](docs/agents/README.md) for the review checklist.
4. Add a [lesson](docs/agents/lessons.md) when a merged bug or incident
   reveals a rule that would have caught it.

## Code standards

Read [code standards](docs/agents/code-standards.md) before writing code. It
covers change scope, red-first tests, Go/Python/TypeScript rules, docs,
commits and PR bodies. The human entry point remains
[CONTRIBUTING](CONTRIBUTING.md).

Scoped instructions add local navigation only:

- [services/match](services/match/AGENTS.md): Go layers, journal/CAS, adapters.
- [tests/e2e](tests/e2e/AGENTS.md): suite layout, real-stack rules, evidence.

## Current high-risk paths

| Path | Rule | Evidence |
| --- | --- | --- |
| Worker admission refusal | A 409 before a Run exists is retryable scheduling, not a payload conflict. Keep the same key and payload. | `ErrApplyAdmissionRefused`, `e2e-worker-admission`, [2026-11-19 incident](docs/project/incidents/2026-11-19-worker-admission-refused.md) |
| Archive with a never-admitted apply | Abandon and settle the archive intent as absent only after the worker's trusted catalog proves the topology absent; never submit a Destroy for a workspace-only record. A recorded Run reference or missing evidence blocks. | `archiveDurable`, `abandonUnadmittedApply`, reconcile unit tests |
| Reset during pending teardown | Reject reset while the assignment still has `suspend_pending`; do not create a running request that can only wait on a failed suspend. Clean the old generation through its worker first. | `reset_requests` admission, `e2e-multihost-failures` |
| Abandoned reset | Abandoning stops waiting only. The old generation stays quarantined, its release intent remains, and it is never marked released or reused until the worker proves cleanup. | reset abandon tests, `e2e-multihost-failures` |
| Failed Apply closure | A returned failed Apply/Destroy closes its Run and produces a host stop receipt; it must not leave an open execution grant. | `FinishReturnedFailure` (Sysbox repo, `pkg/hostsupervisor`), `e2e-failure-recovery`, [2026-11-16 incident](docs/project/incidents/2026-11-16-reset-stuck.md) |
| Policy evidence identity | Identify namespaces by lifetime, never by a reused inode; legacy evidence without lifetime fails closed. | Sysbox policy lifetime tests |
| Observation export | Bind continuations to the committed manifest prefix and segment/byte offset; missing/truncated evidence is an error. | [observation](docs/concepts/observation.md), `e2e-observation-export` |
| Placement | Record before first Apply; on refusal, wait or free capacity on that worker, never re-place. | [distributed-runtime](docs/concepts/workers-and-placement.md) |
| Mounted test configs | `deploy/config` must be readable by its container users; E2E checks this before compose starts. | `Stack.start` preflight |

## Repository map

- `apps/match`: authenticated competition/admin UI; primitives in
  `src/components/ui`, theme in `src/styles/tokens.css`.
- `services/match`: Go module (`internal/core` pure, `internal/app` ports,
  `internal/adapter` I/O, `cmd/` assembly); `api/` contracts; `migrations/`
  append-only.
- `campaigns/scenarios/{prod,test,archive}`: immutable scenario bundles;
  `campaigns/README.md` owns naming, tiers and promotion.
- `deploy/`, `scripts/`: Compose assets and operational CLIs.
- `tests/`: unit and E2E harness; `tests/e2e/cases/{single_host,multihost,private,external}`
  grouped by environment; shared fixtures in `tests/e2e/support/`.
- `docs/`: `get-started/`, `concepts/`, `guides/`, `runbooks/`, `reference/`, `development/`; `docs/agents/` for agent standards and lessons;
  `docs/project/incidents/` for production incidents.

## Verification

- Focused test first; then affected suites. New concurrent code needs
  `go test -race`.
- `make build`, `make check`, `make test-unit`, `make test-db` and
  `python3 -m pytest tests/python tests/e2e/unit -q` cover distinct layers.
- Real-stack suites are serial: `make e2e-multihost*`, `e2e-worker-admission`,
  `e2e-failure-recovery`, and the single-host `e2e-*` targets. Follow the
  [E2E map](tests/e2e/README.md) for prerequisites.
- Report skipped, failed or unrun checks plainly; they are not evidence.

## Pull requests and merge

- One theme per PR; describe the problem, final behavior, validation and
  material limits.
- Do not bypass branch protection or required checks.
- Never merge a PR without the maintainer's explicit approval.
- Keep the worktree clean and separate from unrelated sessions.
