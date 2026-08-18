# Pilot Production Completion Implementation Plan

> **For agentic workers:** Execute each task test-first and request review at every commit boundary.

**Goal:** Replace the partial pilot implementation with a truthful, durable,
API-only two-team competition that passes the real four-Sandbox gate.

**Architecture:** PostgreSQL transactions establish attempt ownership and
outbox intents before side effects. River coordinates generic Sandbox, Access,
verification, abort, end, and cleanup workflows. Sysbox remains the topology
executor; `internal/scenarioverify` consumes only public node and guest APIs.

**Tech Stack:** Go, PostgreSQL/pgx, River, Sysbox, Ansible, WireGuard,
nftables, Docker Compose, Prometheus.

## Global Constraints

- Preserve immutable Revisions and the generic Sandbox/Sysbox boundary.
- Never persist or log Canary plaintext, profile tokens, private keys, or
  provider credentials.
- All mutations require RBAC, optimistic versions, audit identity, request
  digest, and atomic idempotency.
- Every terminal claim needs both database and runtime evidence.
- Do not mark the pilot complete before the privileged four-Sandbox gate.

### Task 1: Allocate Attempt-Scoped Sandboxes Before Side Effects

**Files:**
- Modify: `internal/competition/preparation.go`, `ports.go`, `service.go`
- Modify: `internal/adapters/postgres/competition_pilot.go`
- Create: `internal/adapters/postgres/migrations/021_pilot_recovery.sql`
- Test: domain, PostgreSQL, race, and integration Preparation tests

**Deliverable:** `BeginCompetitionPreparation` transactionally creates four
attempt-scoped Sandbox rows, network leases, attempt/cleanup ownership rows,
and both generic provision and item intents. Replacement allocates attempt+1
with a new ID and waits for old cleanup.

**Gate:**

```bash
go test -race ./internal/competition ./internal/adapters/postgres ./internal/adapters/competitionrunner ./tests/integration
```

### Task 2: Make Generic Cleanup Convergent

**Files:**
- Modify: `internal/sandbox/destroy.go`, model/ports
- Modify: PostgreSQL Sandbox adapter and River destroy worker
- Modify: `internal/adapters/sysbox/provider.go`
- Test: handle-less cancel, metadata-only topology delete, generation fence,
  Worker redelivery, cross-process lock

**Deliverable:** pending no-handle Sandbox cancellation never calls provider;
plan-only Sysbox topology deletion does not require a capable Agent; all
provider mutation uses a database-backed execution lock.

**Gate:**

```bash
go test -race ./internal/sandbox ./internal/adapters/postgres ./internal/adapters/river ./internal/adapters/sysbox
```

### Task 3: Add Durable Preparation Abort

**Files:**
- Create: `internal/competition/abort.go`, tests
- Modify: Competition/Preparation state models and ports
- Modify: PostgreSQL competition adapter/migration 021
- Modify: River competition workers and daemon registration
- Modify: admin HTTP API, OpenAPI, metrics

**Deliverable:** atomic abort command/outbox/audit/idempotency, cleanup target
coordinator, blocked/retry state, legacy exact resolver, and completion only
after provider/access/network cleanup evidence.

**Gate:**

```bash
go test -race ./internal/competition ./internal/adapters/postgres ./internal/adapters/river ./internal/transport/httpapi
```

### Task 4: Replace Uploaded Preflight With Server Evaluation

**Files:**
- Modify: `internal/competition/preflight.go`, service ports
- Create: Catalog/Sysbox/network/deployment preflight adapters
- Modify: admin API and OpenAPI
- Test: fabricated report rejection, real plan/inventory/capacity failures,
  zero side effects

**Deliverable:** `/preflight/run` computes and persists a bounded report from
real platform evidence. The old report-upload route is removed.

**Gate:**

```bash
go test -race ./internal/competition ./internal/adapters/sysbox ./internal/transport/httpapi ./tests/contract
```

### Task 5: Implement Real Scenario Service And Network Verification

**Files:**
- Create: `internal/scenarioverify/` model, parser, verifier, tests
- Modify: Catalog Bundle parsing and validator composition
- Modify: Sysbox client node-address query and Competition Runner wiring
- Modify: both trial Scenario manifests/topologies/check manifests
- Test: parser, GuestExec calls, allow/deny probes, service/network fault
  injection

**Deliverable:** real services run on all declared roles; Service Health and
Network Check execute guest probes and cannot degrade to `SandboxReady` checks.

**Gate:**

```bash
go test -race ./internal/scenarioverify ./internal/catalog ./internal/adapters/competitionrunner ./tests/contract ./tests/integration
```

### Task 6: Complete Sysbox Heterogeneous Prerequisites

**Files:**
- In Sysbox: implement/register libvirt SSH GuestExec and GuestFiles with tests
- Add/modify: CyberField Sysbox readiness script and operations documentation
- Test: Docker, Firecracker, and libvirt node address, exec, and file public
  API contracts

**Deliverable:** the selected Sysbox Agent advertises all required
capabilities, uses prepared kernel/rootfs/qcow2/key assets, and passes one
heterogeneous validate/plan/apply/guest-op/destroy smoke test.

### Task 7: Make End, Destroy, Archive, Canary, And Observation Complete

**Files:**
- Modify: Competition lifecycle domain/store/River workers
- Modify: Access bulk revoke and Ingress reconciliation
- Modify: generated-value retirement and Secret Store cleanup
- Modify: Observation API/wiring/validation and metrics
- Test: new-Connection race, all attempt cleanup, residue checks, restart,
  metadata retention

**Deliverable:** End and Destroy are durable; Archive requires exhaustive
cleanup; Canary/Observation metadata remains without secret payloads.

**Gate:**

```bash
go test -race ./internal/competition ./internal/access ./internal/sandbox ./internal/initialization ./internal/observation ./internal/transport/httpapi
```

### Task 8: Add API-Only And Privileged Pilot Gates

**Files:**
- Create: `tests/e2e/competition_pilot_test.go`
- Create: `scripts/pilot/` deploy, run, fault, cleanup, diagnostics scripts
- Modify: Makefile, Compose checks, operations documentation

**Deliverable:** automated API-only lifecycle plus real four-Sandbox gate:
four Assignments/Runners, profile once/rotate, Canary cases, allow/deny and
cross-Sandbox isolation, replacement, component restarts, fault injection,
End/Destroy/Abort/Archive, and zero residue.

**Final gates:**

```bash
go test ./...
go test -race ./...
go vet ./...
make release-gate
make pilot-gate
git diff --check
```

Record non-secret evidence in
`docs/operations/pilot-acceptance-2026-08-18.md` and request an independent
code review over the complete commit range.
