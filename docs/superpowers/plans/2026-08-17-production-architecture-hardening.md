# Production Architecture Hardening Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:executing-plans to implement this plan task-by-task.

**Goal:** Make CyberField repeatably deployable with Docker Compose, restart-safe, idempotent, diagnosable, and ready for future multi-host Ingress Agents.

**Architecture:** Keep a modular Go monolith for the API and Worker, organized by business domain with explicit application services and ports. Keep Sysbox as a host prerequisite and isolate privileged host networking in the Ingress Agent. Add Compose health dependencies, startup reconciliation, failure-injection tests, and a single controlled deployment command.

**Tech Stack:** Go, PostgreSQL 16, River, Docker Compose, Sysbox HTTP API, WireGuard, nftables, Unix sockets, POSIX shell.

## Global Constraints

- API and Worker never execute `ip`, `wg`, `nft`, or `iptables` directly.
- Only Ingress Agent receives `CAP_NET_ADMIN`.
- Sysbox remains an externally installed host prerequisite.
- Existing API behavior, migrations, and real ingress gate remain compatible.
- CyberField-owned resources are labeled and cleanup never targets unrelated environments.

### Task 1: Freeze Architecture Boundaries

**Files:**
- Create: `internal/sandbox/ports.go`, `internal/access/ports.go`, `internal/network/ports.go`
- Modify: `internal/core/ports.go`, `internal/workflow/provision.go`, `internal/api/access.go`
- Test: `internal/sandbox/ports_test.go`, `internal/access/ports_test.go`

- [ ] Add compile-time tests documenting the provider, ingress, and repository interfaces.
- [ ] Move only interface declarations and aliases first; preserve current implementations.
- [ ] Update workflow and API constructors to consume ports instead of concrete infrastructure types.
- [ ] Run `go test ./internal/...` and `go vet ./...`.

### Task 2: Extract Application Services by Domain

**Files:**
- Create: `internal/sandbox/service.go`, `internal/access/service.go`, `internal/competition/service.go`, `internal/network/service.go`
- Modify: `internal/api/server.go`, `internal/api/access.go`, `internal/workflow/provision.go`, `internal/infra/jobs/access.go`
- Test: corresponding `*_test.go` files

- [ ] Write failing service tests for provisioning, Lease apply/revoke, and profile rotation.
- [ ] Move orchestration from HTTP handlers and River job wrappers into domain services.
- [ ] Keep jobs as thin adapters that load identity, call a service, and classify retry/terminal errors.
- [ ] Verify existing contract and integration tests remain green.

### Task 3: Centralize State Transitions and Reconciliation

**Files:**
- Create: `internal/sandbox/lifecycle.go`, `internal/access/lifecycle.go`, `internal/platform/reconcile/reconciler.go`
- Modify: `internal/core/sandbox.go`, `internal/ingress/service.go`, `cmd/cyberfieldd/main.go`
- Test: lifecycle and reconciliation tests

- [ ] Add failing tests for restart recovery, stale generation fencing, and desired/observed drift.
- [ ] Centralize legal Sandbox and Lease transitions.
- [ ] Add bounded periodic reconciliation with non-fatal diagnostics and durable retry scheduling.
- [ ] Ensure startup reconciliation is complete before reporting Worker readiness.

### Task 4: Make Compose Startup Self-Diagnosing

**Files:**
- Modify: `deployments/compose/compose.yaml`, `deployments/compose/.env.example`
- Create: `deployments/compose/healthcheck-sysbox.sh`, `scripts/cyberfield-up.sh`, `scripts/cyberfield-down.sh`, `scripts/cyberfield-status.sh`
- Test: `tests/contract/compose_deployment_test.go`

- [ ] Add active Sysbox healthcheck with clear URL, agent, and token diagnostics.
- [ ] Add API, Worker, PostgreSQL, and Ingress Agent health conditions and bounded startup retries.
- [ ] Add an idempotent one-command up flow that validates host prerequisites, creates runtime directories, checks key permissions, and runs migrations through the control plane.
- [ ] Add a scoped down flow that removes only the Compose project and CyberField-owned host resources.
- [ ] Verify `docker compose config`, shell syntax, and contract assertions.

### Task 5: Harden Agent Restart and Failure Recovery

**Files:**
- Modify: `internal/ingress/linux_helper.go`, `internal/ingress/unix_helper.go`, `cmd/cyberfield-ingress/main.go`
- Create: `internal/ingress/reconcile.go`
- Test: `internal/ingress/reconcile_test.go`, `cmd/cyberfield-ingress/restart_test.go`

- [ ] Write failing tests for partial interface state, missing nftables table, command timeout, and Agent restart.
- [ ] Reconcile gateway interface, key, address, listen port, forwarding, and owned firewall objects idempotently.
- [ ] Persist and reload peer/lease mappings before serving requests.
- [ ] Return structured readiness diagnostics identifying the failed subsystem and recovery action.

### Task 6: Add Failure Injection and Concurrency Gates

**Files:**
- Modify: `scripts/single-host/ingress-gate.sh`, `scripts/single-host/start.sh`
- Create: `scripts/single-host/fault-gate.sh`, `tests/e2e/recovery_test.go`, `tests/e2e/concurrency_test.go`

- [ ] Add controlled command-failure injection to the fake/helper test path only.
- [ ] Restart API, Worker, and Agent during pending apply/revoke workflows and assert convergence.
- [ ] Run concurrent Runner leases on distinct transport subnets and assert exact isolation.
- [ ] Assert no active peer, namespace, veth, or temporary profile residue after teardown.

### Task 7: Release Verification and Operations Documentation

**Files:**
- Modify: `docs/operations/single-host.md`, `docs/operations/ingress.md`, `README.md`, `Makefile`
- Create: `docs/operations/production-compose.md`

- [ ] Add `make compose-up`, `make compose-down`, `make compose-status`, and `make release-gate` targets.
- [ ] Document host prerequisites, environment generation, diagnostics, rollback, and multi-host Agent topology.
- [ ] Run full unit, race, integration, contract, shell, vet, and diff checks.
- [ ] Record live deployment evidence without exposing credentials or private keys.
