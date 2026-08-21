# Two-Team Two-Challenge Pilot Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Provide a backend-only competition workflow that pre-creates four exclusive, verified Sandboxes for two Teams and two immutable Challenges, atomically assigns them, and manages participant access through APIs.

**Architecture:** `internal/competition` extends generic Catalog, Sandbox, Initialization, Access, and Observation through consumer-owned ports. PostgreSQL stores lifecycle and atomic Assignment state, River performs preparation/end/destroy, HTTP exposes administrator and participant APIs, and Sysbox remains the sole topology executor.

**Tech Stack:** Go 1.24, PostgreSQL/pgx, River, OpenAPI, Docker Compose, Sysbox, Ansible, WireGuard, Prometheus.

## Global Constraints

- Begin only after the restructure passes every production-equivalence gate.
- Competition is created before Teams, Challenges, or infrastructure.
- Pilot size is exactly two Teams, one 3-Docker-node Challenge, one 6-Docker + 3-Firecracker + 1-libvirt Challenge, four exclusive Sandboxes, four Assignments.
- Creating a Competition writes metadata only; Preflight is read-only; Preparation follows Freeze and successful Preflight.
- Commit all four Assignments atomically only after all selected Sandboxes are Ready; never partially open.
- Every mutation requires authn, authz, audit metadata, optimistic version, and `Idempotency-Key`.
- Participants use APIs and one-time complete WireGuard profiles; never CLI, provider handles, secret references, host paths, or admin APIs.
- Keep frontend, scoring, Runner hosting, LLM proxying, telemetry payload storage, and shared attack-defense environments outside this pilot.

---

### Task 1: Add Competition lifecycle models

**Files:**
- Create: `internal/competition/competition.go`, `team.go`, `challenge.go`, `preparation.go`, `assignment.go`, `submission.go`, `ports.go`, `service.go`
- Test: matching `*_test.go`

**Interfaces:**
- Consumes: bounded IDs from Catalog, Sandbox, Initialization, Access
- Produces: Competition, membership, Challenge, Preparation/Item, Assignment, Submission, CanaryAssignment, state commands, repositories

- [ ] **Step 1: Write failing lifecycle tests**

Cover:

```text
draft -> frozen -> preparing -> ready -> running -> ended -> archived
                         \-> failed -> preparing
```

Reject edits after Freeze, Prepare without successful Preflight, Open before four Assignments, participant access outside Running, and Archive before cleanup.

- [ ] **Step 2: Verify failure**

```bash
go test ./internal/competition -run 'TestCompetition|TestPreparation|TestAssignment' -count=1
```

Expected: FAIL because types/commands are absent.

- [ ] **Step 3: Implement minimal models**

Use validated typed string states, immutable IDs/timestamps, optimistic `Version`, and deterministic item identity from frozen version + Team ID + Challenge ID.

- [ ] **Step 4: Verify and commit**

```bash
go test ./internal/competition -count=1
git add internal/competition
git commit -m "feat: define competition lifecycle"
```

### Task 2: Persist Competition and atomic Assignments

**Files:**
- Create: `internal/adapters/postgres/migrations/019_competition_pilot.sql`
- Modify: migration embed source
- Create: `internal/adapters/postgres/competition_pilot.go`
- Test: `internal/adapters/postgres/competition_pilot_test.go`

**Interfaces:**
- Consumes: Competition repository/transaction ports
- Produces: durable idempotent commands and `CommitAssignments(ctx, competitionID, preparationID, expectedVersion)`

- [ ] **Step 1: Write failing PostgreSQL tests**

Cover Competition-first creation, frozen snapshots, two Teams/two Challenges, four deterministic items, optimistic conflicts, idempotent replay, replacement history, and all-or-nothing Assignment commit.

- [ ] **Step 2: Verify schema failure**

```bash
go test ./internal/adapters/postgres -run 'TestCompetitionPilot|TestCommitAssignments' -count=1
```

Expected: FAIL because migration 019 is absent.

- [ ] **Step 3: Add normalized schema and constraints**

Create Competition, membership, Challenge, Preflight, Preparation, item/attempt, Assignment, Submission, CanaryAssignment, and command-idempotency tables. Add uniqueness for Competition+Team, Competition+Challenge, Preparation+Team+Challenge, Assignment+Team+Challenge, selected Sandbox, and subject+idempotency key.

- [ ] **Step 4: Implement atomic Assignment commit**

Lock Competition and four selected items; require four Ready Sandboxes at expected generations; insert four Assignments/CanaryAssignments and transition to Ready in one transaction. Roll back on any mismatch.

- [ ] **Step 5: Verify and commit**

```bash
go test ./internal/adapters/postgres -count=1
git add internal/adapters/postgres
git commit -m "feat: persist competition preparation and assignments"
```

### Task 3: Implement structured read-only Preflight

**Files:**
- Create: `internal/competition/preflight.go`
- Test: `internal/competition/preflight_test.go`
- Modify: `internal/adapters/sysbox/provider.go`
- Test: `internal/adapters/sysbox/provider_test.go`

**Interfaces:**
- Consumes: frozen Challenges, Catalog revisions, Sysbox validate/plan/inventory/evidence, network/client capacity
- Produces: bounded ordered `PreflightReport` checks with state, class, Challenge, and operator action

- [ ] **Step 1: Write failing aggregate tests**

Cover revision digest/publication, validate/plan, one capable Agent, KVM/libvirt/Docker/artifact/disk readiness, four CIDRs/client addresses, certified aggregate resource envelope, reserved networks, and recent guest exec/file evidence.

- [ ] **Step 2: Verify failure**

```bash
go test ./internal/competition ./internal/adapters/sysbox -run TestPreflight -count=1
```

- [ ] **Step 3: Implement read-only aggregation**

Return all bounded failed checks in stable order. Never create Sandbox intent, apply provider state, allocate network, or enqueue work.

- [ ] **Step 4: Verify and commit**

```bash
go test ./internal/competition ./internal/adapters/sysbox -count=1
git add internal/competition internal/adapters/sysbox
git commit -m "feat: add competition capacity preflight"
```

### Task 4: Build immutable trial Scenario Bundles

**Files:**
- Create: `scenarios/trial-small/scenario.yaml`, `topology.hcl`, `initialization/manifest.yaml`, `initialization/playbook.yaml`, `verification/services.yaml`
- Create: equivalent files under `scenarios/trial-mixed/`
- Test: `tests/contract/trial_scenarios_test.go`

**Interfaces:**
- Consumes: Scenario Bundle schema, Sysbox HCL model, Initialization/Canary schema
- Produces: 3-Docker and 6-Docker + 3-Firecracker + 1-libvirt Revisions

- [ ] **Step 1: Write failing contract tests**

Parse with the real Catalog parser and Sysbox validate/plan adapter. Assert exact runtime counts, node uniqueness, services, initialization, Canary destination, default-deny Egress, and certified resources.

- [ ] **Step 2: Verify missing-bundle failure**

```bash
go test ./tests/contract -run TestTrialScenarioBundles -count=1
```

- [ ] **Step 3: Add small Bundle**

Define `gateway/web -> application -> database` as three Docker nodes with topology-owned links/routes, verifiable services, and leased-CIDR parameterization.

- [ ] **Step 4: Add mixed Bundle**

Define edge, public-service, application, data, legacy zones using exactly 6 Docker, 3 Firecracker, 1 libvirt VM with guest exec/file and service checks.

- [ ] **Step 5: Validate and commit**

```bash
go test ./tests/contract -run TestTrialScenarioBundles -count=1
git add scenarios tests/contract/trial_scenarios_test.go
git commit -m "feat: add trial competition scenarios"
```

### Task 5: Add durable Preparation

**Files:**
- Create: `internal/competition/prepare.go`, `replace.go`
- Test: `internal/competition/prepare_test.go`
- Create: `internal/adapters/river/competition.go`
- Test: `internal/adapters/river/competition_test.go`

**Interfaces:**
- Consumes: Sandbox prepare/observe, Initialization, service/network verification, Competition repositories
- Produces: four-item River workflow; two small parallel lanes and one serialized mixed lane

- [ ] **Step 1: Write failing orchestration tests**

Assert Freeze+Preflight prerequisites, atomic four intents/items, job uniqueness, small concurrency, mixed serialization, every readiness stage, restart resume, preserved successes, and one-item replacement with new Sandbox/Canary.

- [ ] **Step 2: Verify failure**

```bash
go test ./internal/competition ./internal/adapters/river -run 'TestPrepare|TestReplacement' -count=1
```

- [ ] **Step 3: Implement domain orchestration and River workers**

Persist each stage before enqueueing the next. Arguments carry only Competition/Preparation/Item ID and expected version; workers reload state and use stable uniqueness keys.

- [ ] **Step 4: Implement atomic Ready gate**

After each item reaches Ready, call `CommitAssignments`; “others not ready” is a bounded no-op and transaction conflicts retry. Never create partial Assignments.

- [ ] **Step 5: Verify and commit**

```bash
go test ./internal/competition ./internal/adapters/river ./internal/adapters/postgres -count=1
git add internal/competition internal/adapters/river internal/adapters/postgres
git commit -m "feat: prepare exclusive competition sandboxes"
```

### Task 6: Bind Canary ownership and submissions

**Files:**
- Create: `internal/competition/canary.go`
- Test: `internal/competition/canary_test.go`
- Modify: `internal/competition/submission.go`
- Modify: `internal/adapters/postgres/competition_pilot.go`

**Interfaces:**
- Consumes: selected generation Canary metadata and `initialization.ValueVerifier`
- Produces: Assignment-scoped CanaryAssignment and idempotent accepted/invalid/duplicate Submission

- [ ] **Step 1: Write failing ownership tests**

Only active Assignment Canary may validate. Retired replacement, other Team/Challenge/Sandbox/generation candidates fail without plaintext, digest, or near-match disclosure.

- [ ] **Step 2: Verify failure**

```bash
go test ./internal/competition -run 'TestCanaryAssignment|TestSubmission' -count=1
```

- [ ] **Step 3: Implement through ValueVerifier**

Record Team, Challenge, Assignment, Canary instance, timestamp, audit subject, result, and idempotency key. Keep plaintext in Secret Store/guest only and constant-time comparison in the existing path.

- [ ] **Step 4: Verify and commit**

```bash
go test ./internal/competition ./internal/initialization ./internal/adapters/postgres -count=1
git add internal/competition internal/adapters/postgres
git commit -m "feat: bind canaries to competition assignments"
```

### Task 7: Enforce participant Connection ownership

**Files:**
- Create: `internal/competition/access.go`
- Test: `internal/competition/access_test.go`
- Modify: `internal/access/service.go`, `rotate.go`, `revoke.go`
- Test: matching Access tests

**Interfaces:**
- Consumes: authenticated Team, Running Competition, owned Assignment, Access Connection service
- Produces: stable Assignment Connection with replaceable one-time profile/Lease

- [ ] **Step 1: Write failing auth and rotation tests**

Allow creation only in Running for owner; AllowedIPs only Assignment CIDR; download once; rotation activates new Lease then revokes old without changing Assignment/Sandbox/services/Canary.

- [ ] **Step 2: Verify failure**

```bash
go test ./internal/competition ./internal/access -run 'TestParticipantConnection|TestAssignmentRotation' -count=1
```

- [ ] **Step 3: Implement consumer-owned Access port**

Competition passes Sandbox ID, generation, CIDR, participant, Connection ID. Access remains unaware of Challenges and runs existing durable profile/rotate/revoke behavior.

- [ ] **Step 4: Verify and commit**

```bash
go test ./internal/competition ./internal/access ./internal/adapters/ingress/client ./internal/adapters/ingress/agent -count=1
git add internal/competition internal/access
git commit -m "feat: authorize assignment runner connections"
```

### Task 8: Add administrator and participant HTTP APIs

**Files:**
- Create: `internal/transport/httpapi/competition_admin.go`, `competition_participant.go`
- Test: matching `*_test.go`
- Modify: `internal/transport/httpapi/server.go`, `api/openapi.yaml`

**Interfaces:**
- Consumes: Competition command/query and participant interfaces
- Produces: admin lifecycle, preparation matrix, Assignment, Connection/profile, submission APIs

- [ ] **Step 1: Write failing route/RBAC/idempotency tests**

Cover approved admin routes plus participant Assignment list/detail, profile create/download/rotate, submission. Assert role separation, Team ownership, strict JSON, bounded errors, version, audit subject, and Idempotency-Key.

- [ ] **Step 2: Verify missing routes**

```bash
go test ./internal/transport/httpapi -run 'TestCompetitionAdmin|TestCompetitionParticipant' -count=1
```

- [ ] **Step 3: Implement handlers/DTOs**

Preparation is Team-by-Challenge with bounded stage/state/timing/failure. Omit provider handles, Canary material, credentials, secret refs, host paths, Sysbox private state.

- [ ] **Step 4: Validate OpenAPI and commit**

```bash
go test ./internal/transport/httpapi ./scripts/validate-openapi ./tests/contract -count=1
git add internal/transport/httpapi api/openapi.yaml tests/contract
git commit -m "feat: expose competition administration APIs"
```

### Task 9: Add End, retention, Destroy, and recovery

**Files:**
- Create: `internal/competition/lifecycle.go`
- Test: `internal/competition/lifecycle_test.go`
- Modify: River Competition worker and PostgreSQL Competition adapter

**Interfaces:**
- Consumes: Access bulk revoke, Sandbox destroy/reclaim, observation retention
- Produces: durable Open/End/Destroy/Archive and restart reconciliation

- [ ] **Step 1: Write failing workflow tests**

Open requires Ready; End closes participant APIs and revokes active/pending Leases; retention keeps Sandboxes; Destroy reclaims selected Sandboxes/networks/Canaries/peers/operations; Archive requires cleanup; restart resumes nonterminal operations.

- [ ] **Step 2: Verify failure**

```bash
go test ./internal/competition ./internal/adapters/river -run 'TestOpen|TestEnd|TestDestroy|TestArchive|TestRecovery' -count=1
```

- [ ] **Step 3: Implement durable lifecycle**

Persist intent and close authorization before revokes. Make revoke/destroy/retire/absence checks idempotent and failures resumable with bounded classes.

- [ ] **Step 4: Verify and commit**

```bash
go test ./internal/competition ./internal/adapters/river ./internal/adapters/postgres ./internal/access ./internal/sandbox -count=1
git add internal/competition internal/adapters/river internal/adapters/postgres
git commit -m "feat: manage competition retention and cleanup"
```

### Task 10: Add bounded Observation correlation

**Files:**
- Create: `internal/observation/model.go`, `ports.go`, `service.go`
- Test: `internal/observation/service_test.go`
- Modify: PostgreSQL Competition adapter

**Interfaces:**
- Consumes: Competition/Team/Challenge/Assignment/Sandbox/generation/node IDs and external health/reference adapters
- Produces: truthful `ready|degraded|failed|unsupported` status and bounded references

- [ ] **Step 1: Write failing observation tests**

External LLM gateway, SysArmor/Falco/Tetragon, flow/PCAP, service-log sources report state/reference without payload storage; missing data is never Ready.

- [ ] **Step 2: Verify failure**

```bash
go test ./internal/observation -count=1
```

- [ ] **Step 3: Implement registration/status**

Store correlation IDs, source type, health, time window, external reference, bounded failure only. Vendor SDKs remain adapters.

- [ ] **Step 4: Verify and commit**

```bash
go test ./internal/observation ./internal/adapters/postgres -count=1
git add internal/observation internal/adapters/postgres
git commit -m "feat: correlate competition observation sources"
```

### Task 11: Add metrics and automated E2E acceptance

**Files:**
- Modify: `internal/transport/httpapi/metrics.go`
- Test: `internal/transport/httpapi/metrics_test.go`
- Create: `tests/e2e/competition_pilot_test.go`
- Modify: operations docs

**Interfaces:**
- Consumes: Competition, Preparation, Assignment, River, Sandbox, Access, Observation queries
- Produces: bounded Prometheus metrics and API-only E2E coverage

- [ ] **Step 1: Write failing metrics/E2E tests**

Cover Competition state, item stage/duration/failure, Assignment count, active Connections, cleanup, River backlog, terminal snooze age, Sandbox, initialization, observation. Exclude tokens, Team-controlled text, Sandbox IDs, secrets from labels.

- [ ] **Step 2: Verify failure**

```bash
go test ./internal/transport/httpapi ./tests/e2e -run 'TestCompetitionMetrics|TestCompetitionPilot' -count=1
```

- [ ] **Step 3: Implement metrics and API-only lifecycle test**

Drive Competition create, Teams/Challenges, Freeze, Preflight, Prepare, four Ready items, four Assignments, Open, Team lists, submissions, End, retention, Destroy, Archive through HTTP only.

- [ ] **Step 4: Run full gates and commit**

```bash
go test ./...
go test -race ./...
go vet ./...
make test-ansible-connection
make release-gate
git diff --check
git add internal/transport/httpapi tests docs
git commit -m "test: cover competition pilot lifecycle"
```

### Task 12: Run the real pilot gate

**Files:**
- Modify: no source files unless a failing acceptance check proves a regression

**Interfaces:**
- Consumes: production Compose, host Sysbox, both Revisions
- Produces: four exclusive Ready Sandboxes, four Assignments, isolated access, cleanup evidence

- [ ] **Step 1: Publish and preflight**

Require plans of 3 Docker and 6 Docker + 3 Firecracker + 1 libvirt. Structured capacity/capability checks pass before any Sandbox intent.

- [ ] **Step 2: Prepare four Sandboxes**

Two small run parallel; mixed runs serially. Require unique topology, CIDR, Canary, generation, operations and totals: 18 Docker, 6 Firecracker, 2 libvirt, 26 nodes.

- [ ] **Step 3: Prove Assignment and isolation**

Four Assignments appear atomically; each Team lists two. Four real Runner profiles reach only their target. Cross-Team, same-Team cross-Challenge, sibling, host-management, and disallowed Egress fail.

- [ ] **Step 4: Prove profile, Canary, replacement**

Profile downloads once; rotation revokes old Lease; Canary validates only for active Assignment; one injected mixed failure replaces only that item.

- [ ] **Step 5: Prove restart, End, Destroy**

Restart API, Worker, Ingress Agent, Sysbox Agent, PostgreSQL. No duplicate topology/lost state. End revokes access. Destroy removes all owned topology, CIDRs, peers, namespaces, routes, operations while preserving audit/submission/observation metadata.

- [ ] **Step 6: Record acceptance**

Document bounded API outcomes, counts, classes, recovery timings, cleanup proof without credentials, private keys, profile tokens, provider handles, or deployment identity.

```bash
git add docs/operations
git commit -m "docs: record two-team pilot acceptance"
```

### Task 13: Make pilot capacity admission explicit

**Files:**
- Modify: `../sysbox/pkg/config/service.go`
- Modify: `../sysbox/pkg/api/evaluation_service.go`
- Modify: `internal/adapters/sysbox/evaluation.go`
- Modify: `internal/adapters/postgres/infrastructure_evidence.go`
- Modify: `deployments/compose/compose.yaml`, `.env.example`

**Interfaces:**
- Consumes: physical Agent inventory and immutable Revision topology
- Produces: audited effective vCPU capacity with strict memory/disk admission

- [ ] Add failing config, evaluation, adapter, and persistence tests.
- [ ] Add a bounded Sysbox server-side CPU overcommit ratio, defaulting to 1.
- [ ] Exclude pullable OCI references from required local artifact count.
- [ ] Persist the ratio and effective CPU in CyberField infrastructure evidence.
- [ ] Set the pilot Compose ratio to 4 and rerun the real four-Sandbox gate.
