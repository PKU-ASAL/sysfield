# Production Ingress Hardening Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Close the final production security, reconciliation, idempotency, cleanup, deployment, and gate-validation gaps in API-driven Ingress.

**Architecture:** Keep the control plane non-privileged and database-driven. The Ingress Agent alone owns host network policy; PostgreSQL remains the source of durable desired state; Connection and profile workflows compensate failures without coupling competition behavior into the generic Ingress layer.

**Tech Stack:** Go 1.26, PostgreSQL 16, River, WireGuard, iptables/nftables, Docker Compose, shell gates.

## Global Constraints

- Preserve existing Sandbox, Connection, Lease, and live network state during implementation.
- Write and run a failing regression test before every production-code behavior change.
- Do not expose profile plaintext, tokens, private keys, or administrator credentials.
- Keep API, Worker, Agent, Connection, and Profile responsibilities separate.
- Do not commit unless the user explicitly requests a commit.

---

### Task 1: Protect the Gateway Host Input Boundary

**Files:**
- Modify: `internal/ingress/linux_helper.go`
- Modify: `internal/ingress/linux_helper_test.go`

**Interfaces:**
- Consumes: `LinuxHelper.Interface` and the existing `CommandRunner`.
- Produces: a reconciled `CYBERFIELD-INGRESS-INPUT` chain attached to `INPUT` with an interface-scoped default drop.

- [ ] Add a failing test requiring `INPUT -> CYBERFIELD-INGRESS-INPUT` and `-i <wg-interface> -j DROP`, including readiness checks.
- [ ] Run `go test ./internal/ingress -run 'Input|Readiness' -count=1` and confirm the new assertion fails.
- [ ] Create and attach the dedicated chain idempotently and reconcile its terminal drop rule.
- [ ] Run `go test ./internal/ingress -count=1` and confirm it passes.

### Task 2: Reconcile Every Expired Lease

**Files:**
- Modify: `internal/core/ports.go`
- Modify: `internal/infra/postgres/access.go`
- Modify: `internal/infra/postgres/access_test.go`
- Modify: `internal/ingress/service.go`
- Modify: `internal/ingress/service_test.go`

**Interfaces:**
- Produces: `ListExpiredAccessLeases(ctx, now, afterExpiresAt, afterID, limit)` keyset pagination over `(expires_at, id)`.

- [ ] Add failing tests for more than one page, a bad first revoke, and a non-advancing cursor.
- [ ] Run the focused tests and confirm starvation remains reproducible.
- [ ] Traverse all pages, continue after per-Lease errors, and return `errors.Join` after processing.
- [ ] Run `go test ./internal/infra/postgres ./internal/ingress -count=1`.

### Task 3: Make Connection Reconciliation Fair and Time-Bounded

**Files:**
- Modify: `internal/core/ports.go`
- Modify: `internal/core/competition.go`
- Modify: `internal/infra/postgres/competition.go`
- Modify: `internal/connection/service.go`
- Modify: `internal/connection/service_test.go`
- Add a migration only if a persisted deadline cannot be derived from existing Lease timestamps.

**Interfaces:**
- Produces: keyset-paged Connection listing and per-Connection error aggregation.
- Produces: timeout compensation that fails and revokes a stale pending Lease while preserving an active current Lease during rotation.

- [ ] Add failing tests proving a bad first Connection cannot starve a promotable second Connection and 1001 rows are traversed.
- [ ] Add a failing test for stale configuring and rotating operations; rotation must preserve the current Lease.
- [ ] Implement paged reconciliation, error aggregation, and durable timeout compensation.
- [ ] Run `go test ./internal/core ./internal/connection ./internal/infra/postgres -count=1`.

### Task 4: Bind Idempotent Replay to the Recoverable Lease

**Files:**
- Modify: `internal/core/ports.go`
- Modify: `internal/infra/postgres/connection_access.go`
- Modify: `internal/infra/postgres/store_test.go`
- Modify: `internal/connection/service.go`
- Modify: `internal/connection/service_test.go`
- Modify: `internal/api/competition.go`
- Modify: `internal/api/competition_test.go`

**Interfaces:**
- Produces: replay results only while the operation Lease remains the Connection's current or pending Lease.

- [ ] Add failing replay tests covering promotion followed by another rotation and replay of the old current Lease while a newer rotation is pending.
- [ ] Confirm stale idempotency keys are rejected instead of returning tokens that the active-only download API cannot consume.
- [ ] Recover only `active + current Lease` or `configuring/rotating + pending Lease`, preserving authorization by Assignment ownership.
- [ ] Run `go test ./internal/connection ./internal/api ./internal/infra/postgres -count=1`.

### Task 5: Make Profile Secret Deletion Retryable

**Files:**
- Modify: `internal/core/ports.go`
- Modify: `internal/profile/service.go`
- Modify: `internal/profile/service_test.go`
- Modify: `internal/infra/postgres/profile.go` if a record state transition is required.

**Interfaces:**
- Produces: record/reference retention until encrypted blob deletion succeeds, so cleanup can be retried without retaining plaintext.

- [ ] Add failing tests for secret deletion failure during discard and consumption.
- [ ] Confirm the durable secret reference remains discoverable after failure.
- [ ] Reorder or stage cleanup so record deletion is the final successful step; return cleanup errors where the API can retry safely.
- [ ] Run `go test ./internal/profile ./internal/infra/postgres -count=1`.

### Task 6: Minimize Deployment Credentials and Strengthen the Real Gate

**Files:**
- Modify: `deployments/compose/compose.yaml`
- Modify: `tests/contract/ingress_deployment_test.go`
- Modify: `scripts/single-host/ingress-gate.sh`
- Modify: `scripts/single-host/scripts_test.go`
- Modify: `docs/operations/ingress.md`

**Interfaces:**
- Produces: API-only administrator credentials and Worker-only Sysbox/Agent credentials.
- Produces: a gate that resolves the peer Sandbox CIDR from durable control-plane data, checks one-time download immediately, and proves host-local services are denied from the Runner namespace.

- [ ] Add failing contract/script tests for credential separation, durable peer-CIDR validation, immediate second-download rejection, and host-input denial.
- [ ] Run `go test ./tests/contract ./scripts/single-host -count=1` and confirm failures.
- [ ] Split Compose environment anchors and update the gate without accepting a caller assertion as proof.
- [ ] Run the focused tests, `sh -n scripts/single-host/ingress-gate.sh`, and Compose config validation.

### Task 7: Full Regression and Production Evidence

**Files:**
- Verify only unless a regression exposes a defect.

**Interfaces:**
- Produces: reproducible evidence for release readiness.

- [ ] Run `gofmt` on changed Go files.
- [ ] Run `go test -count=1 ./...`, `go test -race -count=1 ./...`, and `go vet ./...`.
- [ ] Run PostgreSQL isolated-schema integration/E2E and Python adapter tests.
- [ ] Validate OpenAPI, Compose, migration checksums, and `git diff --check`.
- [ ] Rebuild both production images and run `CYBERFIELD_TEST_INGRESS_IMAGE=cyberfield-ingress:gate go test ./tests/contract -count=1`.
- [ ] Request a fresh read-only global review and fix every Critical/Important finding.
- [ ] Read-only verify the live API, database counts, Sandbox state, and Agent container without restarting them.
