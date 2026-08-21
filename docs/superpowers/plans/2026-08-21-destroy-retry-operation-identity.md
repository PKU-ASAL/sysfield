# Destroy Retry Operation Identity Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Make explicit Sandbox destroy retries create a new Sysbox operation while keeping ordinary delivery and restart recovery idempotent.

**Architecture:** Keep the Sysbox topology as the stable instance identity and derive a deterministic operation key from topology plus Sandbox destroy generation. Persist the key in the adapter handle before mutation and use it for the Sysbox request and ambiguous-run reconciliation, with a narrow topology-only fallback for legacy operations.

**Tech Stack:** Go, `net/http`, SHA-256, `testify`, PostgreSQL/River integration, Docker Compose.

## Global Constraints

- Drive lifecycle recovery through public CyberField APIs; do not modify business state directly in either database.
- Preserve legacy persisted provider handles that do not contain an operation key.
- Keep Sysbox idempotency keys within its 128-character validation limit.
- Do not alter stable topology or `InstanceKey` identity.

---

### Task 1: Generation-Specific Destroy Identity

**Files:**
- Modify: `internal/adapters/sysbox/types.go`
- Modify: `internal/adapters/sysbox/provider.go`
- Test: `internal/adapters/sysbox/provider_test.go`

**Interfaces:**
- Consumes: `sandbox.DestroyRequest.Generation`, `providerHandle.Topology`.
- Produces: deterministic `destroyOperationKey(topology string, generation int64) string` and `providerHandle.OperationKey`.

- [x] **Step 1: Write failing tests**

Add tests proving equal topology/generation inputs are stable, different generations differ, long topology names use a bounded deterministic hash, and `PrepareDestroy` persists the key in both `ExternalID` and its handle.

- [x] **Step 2: Verify RED**

Run: `go test ./internal/adapters/sysbox -run 'TestPrepareDestroy|TestDestroyOperationKey' -count=1`

Expected: FAIL because destroy identity is currently topology-only and the handle has no operation key.

- [x] **Step 3: Implement the identity helper and handle field**

Use readable `destroy:<topology>:g<generation>` keys up to 128 characters. For longer values, return `destroy:<sha256(topology NUL generation)>`. Persist the result before any Sysbox mutation.

- [x] **Step 4: Verify GREEN**

Run: `go test ./internal/adapters/sysbox -run 'TestPrepareDestroy|TestDestroyOperationKey' -count=1`

Expected: PASS.

### Task 2: Exact Request And Reconciliation Identity

**Files:**
- Modify: `internal/adapters/sysbox/types.go`
- Modify: `internal/adapters/sysbox/provider.go`
- Test: `internal/adapters/sysbox/provider_test.go`

**Interfaces:**
- Consumes: persisted `providerHandle.OperationKey` and Sysbox `runResponse.OperationKey`.
- Produces: exact `Idempotency-Key` request behavior and generation-scoped ambiguous reconciliation.

- [x] **Step 1: Write failing tests**

Add tests proving a prepared operation sends its persisted key, ambiguous reconciliation ignores a failed destroy run from an older generation, selects the matching run, and rejects disagreement between `ExternalID` and handle identity.

- [x] **Step 2: Verify RED**

Run: `go test ./internal/adapters/sysbox -run 'TestDestroy.*Generation|TestAmbiguousDestroy.*OperationKey|TestObserveDestroyRejects' -count=1`

Expected: FAIL because current requests and lookup matching use topology-only identity.

- [x] **Step 3: Implement exact matching and legacy fallback**

Retain the operation key through prepared, ambiguous, running, and metadata phases. Match `run.operation_key` when the handle contains a key. Use topology/operation/agent matching only when both the legacy handle and legacy `ExternalID` lack a generation-specific key.

- [x] **Step 4: Verify GREEN and adapter regression**

Run: `go test ./internal/adapters/sysbox -count=1`

Expected: PASS.

### Task 3: Service Regression And Live Recovery

**Files:**
- No planned production file changes.

**Interfaces:**
- Consumes: public competition abort status and retry APIs.
- Produces: cleaned current Competition and zero residual host resources.

- [x] **Step 1: Run focused domain regressions**

Run: `go test ./internal/sandbox ./internal/adapters/sysbox ./internal/adapters/postgres ./internal/adapters/river -count=1`

Expected: PASS.

- [x] **Step 2: Rebuild controlled deployment**

Run: `make compose-up`

Expected: all declared services healthy.

- [x] **Step 3: Recover through public API**

Wait for the current abort operation to become retryable, read all expected versions from the API, invoke the abort retry endpoint, and wait for all four cleanup targets to become `cleaned`.

- [x] **Step 4: Verify zero residue**

Confirm no active Competition Sandbox, `cfp-*` Docker container, Firecracker process/work directory, WireGuard lease/peer, or stale Sysbox topology remains.

### Task 4: Competition And Repository Gates

**Files:**
- Modify only if the gate itself exposes a separately reproduced defect.

**Interfaces:**
- Consumes: production Compose deployment and heterogeneous Sysbox providers.
- Produces: one accepted four-Sandbox pilot run and repository quality results.

- [x] **Step 1: Run the four-Sandbox Competition E2E**

Run the configured `TestCompetitionPilot` with a 65-minute timeout.

Expected: two teams receive four exclusive Sandboxes; profile rotation, canary, replacement, end, archive, destroy, and zero-residue checks pass.

- [x] **Step 2: Run quality gates**

Run CyberField and Sysbox ordinary tests, full race tests, and vet.

Expected: PASS with no race report or vet diagnostic.

- [x] **Step 3: Run the unified pilot gate**

Run: `make pilot-gate`

Expected: release, restart recovery, database fault, heterogeneous environment, and Competition pilot gates all pass.
