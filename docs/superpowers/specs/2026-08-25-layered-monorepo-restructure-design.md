# Layered Monorepo Restructure Design

Date: 2026-08-25
Status: approved (executed in two phases)

> **Revised execution note (2026-08-25).** After hitting the cost of splitting
> white-box tests across the `domain`/`app` boundary, this restructure was
> delivered in two phases. **Phase A (done):** co-located domains under
> `internal/domain`, adapters under `internal/infra`, curated docs, retired the
> single-host runtime, and rewritten architecture gate. **Phase B (deferred):**
> the per-domain `app` layer extraction and the PostgreSQL sub-package split —
> documented in the sections below and to be applied uniformly later.

## Goal

Reorganize the CyberField repository so that its directory structure *is* the
architecture. A reader who opens `internal/` should be able to read the
hexagonal (ports-and-adapters) shape directly off the tree: the dependency
direction is encoded by directory depth, and every domain boundary is aligned
with same-named packages across the layers.

## Principles

1. **Directory depth encodes dependency direction.** `domain` depends on
   nothing but the standard library; `app` depends on `domain`; `transport` and
   `infra` depend on `app` and `domain`; `cmd` is the composition root and may
   import everything. Nothing imports upward.
2. **Domain boundaries are aligned by same-named packages.** The scenario
   domain appears as `domain/scenario`, its use cases as `app/scenario`, and its
   PostgreSQL persistence as `infra/postgres/scenario`. The reader can find all
   of a domain's layers by name.
3. **Adapters are named for the technology they wrap** (postgres, river,
   sysbox, ansible, ingress, secret, artifact, tetragon). Domains are named for
   the bounded context (scenario, sandbox, competition, access,
   initialization, observation).
4. **Top-level directories are named for their role in the system**, not their
   language or artifact type. No grab-bag directories (`packages/`).
5. **No unrelated refactoring.** This restructure moves files and fixes naming;
   it does not change behavior. Migrations must remain byte-identical.

## Target Structure

```
cyberfield/
├── cmd/                       # Process entrypoints = composition roots
│   ├── cyberfield/            # CLI
│   ├── cyberfieldd/           # daemon (api / worker modes)
│   └── cyberfield-ingress/    # privileged ingress agent
│
├── internal/                  # control plane (hexagon)
│   ├── domain/                #   model + ports + pure domain logic (zero deps)
│   │   ├── scenario/          #   (renamed from catalog)
│   │   ├── sandbox/
│   │   ├── initialization/
│   │   ├── access/
│   │   ├── competition/
│   │   └── observation/
│   ├── app/                   #   use cases + workflows (orchestrate ports)
│   │   ├── scenario/
│   │   ├── sandbox/
│   │   ├── initialization/
│   │   ├── access/
│   │   ├── competition/       #   includes runner (from adapters/competitionrunner)
│   │   └── observation/
│   ├── transport/
│   │   └── httpapi/
│   ├── infra/                 #   adapters implementing domain ports
│   │   ├── postgres/          #   split by domain (below)
│   │   │   ├── migrations/    #   30 SQL files, byte-identical
│   │   │   ├── scenario/
│   │   │   ├── sandbox/
│   │   │   ├── initialization/
│   │   │   ├── access/
│   │   │   ├── competition/
│   │   │   ├── observation/
│   │   │   └── store.go       #   composition root + shared helpers
│   │   ├── river/             #   (from adapters/river)
│   │   ├── sysbox/            #   (from adapters/sysbox)
│   │   ├── ansible/           #   (from adapters/ansible)
│   │   ├── ingress/           #   (from adapters/ingress: agent + client)
│   │   ├── secret/            #   (from adapters/secret)
│   │   ├── artifact/          #   (from adapters/artifact)
│   │   └── tetragon/          #   (merge adapters/tetragon + adapters/rollout)
│   ├── platform/
│   │   └── config/
│   └── testkit/               #   test-only helpers (postgres schema)
│
├── tools/                     # Go helper binaries (non-runtime)
│   ├── guestexec-probe/
│   ├── compose-env/
│   └── validate-openapi/      #   (from scripts/validate-openapi)
│
├── web/                       # React web console (consumes transport/httpapi)
├── ansible-plugin/            # Python connection plugin (from packages/ansible-connection)
│
├── schemas/                   # boundary contracts
│   ├── openapi.yaml           #   (from api/openapi.yaml)
│   └── scenario-schema.json   #   (from packages/scenario-schema/schema.json)
│
├── scenarios/                 # scenario content (input to domain/scenario)
├── competitions/              # competition definitions (input to domain/competition)
├── deployments/               # compose / docker / systemd
├── scripts/                   # ops automation (pilot + compose + observation)
├── tests/                     # contract / e2e / integration / architecture
├── docs/                      # curated documentation
├── go.mod / go.sum / Makefile / README.md / .gitignore / .dockerignore
└── data/ .tmp/ references/    # gitignored runtime / scratch (untouched)
```

## Layer Rules

The existing architecture gate (`tests/architecture/boundaries_test.go`) is
rewritten to enforce the new layout. The rules below replace the current
`allowedDomainImports` map and adapter restrictions.

- `domain/<x>` may import only the Go standard library and other `domain/*`
  packages, following the existing domain dependency order:

  ```text
  scenario -> sandbox -> initialization
                      \-> access
  scenario + sandbox + initialization + access -> competition
  scenario + sandbox + competition -> observation
  ```

  Domains must not import `app`, `transport`, `infra`, `platform`, `cmd`,
  `pgx`, `river`, or use `os/exec`.

- `app/<x>` may import `domain/*` and sibling `app/*`; never `transport`,
  `infra`, `platform`, or `cmd`.

- `transport/httpapi` may import `domain/*` and `app/*` projections; never a
  concrete `infra/*` adapter.

- `infra/*` implements `domain/*` ports; it may import `domain/*` and the
  external libraries it wraps (`pgx`, `river`, sysbox clients, etc.). It must
  not import `transport` or `app`.

- `platform/config` imports the standard library only.

- `cmd/*` are composition roots and may import anything below `internal/`.
  `internal/` packages never import `cmd`.

- `pgx` stays within `infra/postgres` and `internal/testkit`; `river` stays
  within `infra/river`; `os/exec` stays within `infra/ansible` and
  `infra/ingress/agent`. `infra/ingress/agent` must not import competition
  concepts.

## Naming / Relocation Table

| Current package | New location | Note |
| --- | --- | --- |
| `internal/catalog` | `internal/domain/scenario` + `internal/app/scenario` | rename catalog→scenario; split model/ports vs service |
| `internal/scenarioverify` | `internal/app/scenario` | merge (scenario verification is a use case) |
| `internal/sandbox` | `internal/domain/sandbox` + `internal/app/sandbox` | split |
| `internal/initialization` | `internal/domain/initialization` + `internal/app/initialization` | split |
| `internal/access` | `internal/domain/access` + `internal/app/access` | split |
| `internal/competition` | `internal/domain/competition` + `internal/app/competition` | split |
| `internal/observation` | `internal/domain/observation` + `internal/app/observation` | split |
| `internal/transport/httpapi` | `internal/transport/httpapi` | unchanged |
| `internal/platform/config` | `internal/platform/config` | unchanged |
| `internal/testkit` | `internal/testkit` | unchanged (test-only) |
| `internal/adapters/postgres` | `internal/infra/postgres` | split by domain (below) |
| `internal/adapters/river` | `internal/infra/river` | |
| `internal/adapters/sysbox` | `internal/infra/sysbox` | |
| `internal/adapters/ansible` | `internal/infra/ansible` | |
| `internal/adapters/ingress` | `internal/infra/ingress` | |
| `internal/adapters/secret` | `internal/infra/secret` | |
| `internal/adapters/artifact` | `internal/infra/artifact` | |
| `internal/adapters/tetragon` | `internal/infra/tetragon` | merge |
| `internal/adapters/rollout` | `internal/infra/tetragon` | merge (Tetragon rollout recorder) |
| `internal/adapters/competitionrunner` | `internal/app/competition` | mislabeled adapter; it is an application use case (maps team/challenge → sandbox, does not execute Sysbox/Ansible) |
| `api/openapi.yaml` | `schemas/openapi.yaml` | |
| `packages/ansible-connection` | `ansible-plugin/` | |
| `packages/scenario-schema/schema.json` | `schemas/scenario-schema.json` | |
| `scripts/validate-openapi` | `tools/validate-openapi/` | |

The `domain` vs `app` split rule, applied uniformly to each domain package:

- **`domain/<x>`**: `model.go`, `ports.go`, and pure state/transition logic
  (invariants, value objects, digests) with no orchestration of external ports.
- **`app/<x>`**: `*_service.go`, `*_workflow.go`, and anything that composes
  multiple ports to carry out a use case.

## PostgreSQL Adapter Split

`internal/adapters/postgres` (65 files: 30 migrations + 35 Go files) becomes
`internal/infra/postgres` with one sub-package per domain. Each postgres file
moves to the sub-package matching its domain:

| Sub-package | Files |
| --- | --- |
| `migrations/` | the 30 SQL files (unchanged, SHA-stable) + `embed.go` |
| `infra/postgres` (root) | `store.go` — the `Store` composition root and shared query/transaction helpers |
| `scenario/` | `scenario.go` |
| `sandbox/` | `sandbox.go` |
| `access/` | `access.go`, `access_intent.go`, `access_profile_request.go`, `connection_access.go`, `profile.go` |
| `competition/` | `competition.go`, `competition_abort.go`, `competition_abort_queries.go`, `competition_archive.go`, `competition_commit_verify.go`, `competition_freeze.go`, `competition_pilot.go`, `competition_submission.go` |
| `initialization/` | `initialization.go` |
| `observation/` | `observation.go` |
| `network/` | `network.go`, `network_allocator.go` |
| `preparation/` | `preparation_attempt.go` |
| `evidence/` | `infrastructure_evidence.go`, `preflight_evidence.go` |
| `metrics/` | `metrics.go` |

Fine-grained grouping of `network`, `preparation`, `evidence`, and `metrics`
may be folded into the owning domain sub-package (e.g. `preparation` and
`evidence` into `competition`) during implementation if they are only consumed
by that domain; the migration must keep every SQL file byte-identical.

The root `infra/postgres` package assembles the sub-packages into the single
`Store` that `cmd` constructs. This mirrors how `domain/*` ports are consumed:
`cmd` depends on the composed `infra/postgres.Store`, not on the sub-packages.

## Deployment Consolidation

Two deployment mechanisms exist today and are partly redundant:

- **Compose** (`deployments/compose` + `scripts/cyberfield-*.sh` +
  `scripts/compose/*`): the documented production deployment
  (`docs/operations/production-compose.md` — "Docker Compose is the supported
  single-host deployment").
- **single-host runtime** (`scripts/single-host/*`): builds Sysbox/CyberField
  from source and runs them as host processes; `docs/operations/single-host.md`
  states it is "intended for development and the retained two-Sandbox
  milestone, not as a production deployment mechanism."

**Decision: keep the Compose deployment as the single deployment path and
retire the single-host runtime.**

- Remove `scripts/single-host/*` (10 scripts) and its `*_test.go` files.
- Remove the `single-host-*` targets from the `Makefile`.
- Remove `docs/operations/single-host.md`.
- Keep `scripts/pilot/*` (the Compose-based E2E gates: competition,
  observation, campaign-L3-easy, heterogeneous, restart-recovery,
  fault-database) and `scripts/compose/*` + `scripts/cyberfield-*.sh`.
- Update `README.md`: replace the "single-host deployment is documented in
  production-compose.md" line with "deployment is Docker Compose, see
  production-compose.md".

Confirmed 2026-08-25: the live deployment is the Compose project
(`cyberfield-prod`); the single-host runtime last ran 2026-08-20 and is
superseded by the Compose-based pilot E2E gates. The retirement above is final.

## Documentation Policy

- **`docs/superpowers/`** shrinks to a curated subset:
  - Delete `docs/superpowers/plans/` (18 executed implementation plans; git
    history preserves them).
  - Keep in `docs/superpowers/specs/` only the architecture-level specs that
    describe the current system — `production-architecture-design.md`,
    `domain-oriented-restructure-design.md`, and this design — and remove the
    completed feature specs (16 → 3).
- **`docs/architecture/modules.md`** is stale (describes the pre-restructure
  `internal/core`, `internal/workflow`, `internal/adapter`, `internal/infra`
  layout). Rewrite it to document the `domain/app/transport/infra/platform`
  layers.
- **`docs/architecture/dependencies.md`** is rewritten to match the Layer Rules
  above.
- **`docs/discussion.md` and `docs/problems.md`** (scratch notes) are removed.
  `docs/investigations/` and `docs/reports/` are kept as reference material.

## Line-Limit Policy

- Production (non-test) Go files stay below **700 lines** (existing gate).
- Test Go files are now capped at **1000 lines** (new gate; previously
  unbounded). This is the only large file split required:
  `internal/adapters/postgres/store_test.go` is 1691 lines and will be split
  alongside the postgres adapter split.

## Migration Strategy

Order matters to keep the build green and the architecture gate enforceable at
each step. Migrate bottom-up along the domain dependency order, running
`go test ./...` and the architecture gate after each phase.

1. **Top-level relocations** (no Go package changes): `api/` → `schemas/`,
   `packages/ansible-connection` → `ansible-plugin/`,
   `packages/scenario-schema` → `schemas/`, `scripts/validate-openapi` →
   `tools/`. Update the `Makefile` and any path references.
2. **Rename + split domains** one at a time, bottom-up: scenario (catalog) →
   sandbox → initialization → access → competition → observation. For each:
   split into `domain/<x>` + `app/<x>`, merge `scenarioverify` into
   `app/scenario`, relocate `competitionrunner` into `app/competition`.
3. **Adapters** → `infra/`: river, sysbox, ansible, ingress, secret, artifact;
   merge rollout + tetragon into `infra/tetragon`.
4. **Split postgres** into `infra/postgres/<domain>` sub-packages; verify
   migration SHA-256 values remain byte-identical.
5. **Rewrite the architecture gate** (`tests/architecture/boundaries_test.go`)
   to the Layer Rules; add the 1000-line test-file cap.
6. **Deployment + docs**: retire `scripts/single-host/*`, rewrite
   `modules.md`/`dependencies.md`, curate `docs/superpowers/`, remove scratch
   docs.

## Verification

- `go build ./...` and `go test ./...` (including `-race`) pass at every phase.
- `go vet ./...` and `git diff --check` pass.
- The rewritten architecture gate passes.
- PostgreSQL migration files are byte-identical (SHA-256) to their pre-move
  values.
- `make release-gate` and `make pilot-gate` pass (with single-host targets
  removed from the gate).
- The Python connection plugin tests still pass (`python3 -m pytest
  ansible-plugin/tests` after relocation).

## Non-Goals / Out of Scope

- No behavioral changes; no new features.
- No splitting of files merely to satisfy the 700-line limit (already met).
- No Go workspace / multi-module split (`go.mod` stays at the repo root).
- `web/`, `data/`, `references/`, `.tmp/` are left structurally untouched.
