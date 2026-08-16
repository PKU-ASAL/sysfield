# WireGuard Ingress Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Implement a real, revocable WireGuard ingress path from Runner clients to their assigned Sandbox, with one-time profiles, helper reconciliation, and destroy/expiry cleanup.

**Architecture:** CyberField persists Access Leases and desired peer state; a privileged `cyberfield-ingress` adapter manages WireGuard, routes, and nftables through a versioned local contract. Lease state becomes active only after observed host state confirms the peer and rules. Sandbox generation and lease IDs fence late operations.

**Tech Stack:** Go, PostgreSQL migrations, River, WireGuard/netlink helper adapter, nftables command adapter, existing CyberField HTTP API.

## Global Constraints

- The private key is returned once and never persisted or logged.
- Production endpoint is explicit; single-host mode may use loopback.
- Missing WireGuard/netlink capability is a hard failure, never a fake profile.
- Only `Ready` Sandbox generations can receive ingress.
- AllowedIPs and forwarding rules isolate each Sandbox CIDR.
- Destroy/revoke/expiry are idempotent and require observed cleanup before terminal state.

### Task 1: Access Lease Domain and Persistence

**Files:** `internal/core/access.go`, `internal/core/ports.go`, `internal/core/events.go`, `internal/infra/postgres/access.go`, `migrations/012_access_leases.sql`, tests.

- [ ] Add states `requested`, `configuring`, `active`, `revoking`, `revoked`, `failed`; model Sandbox ID/generation, public key fingerprint, client address, expiry, helper operation and version.
- [ ] Add repository methods for create, get, list-by-sandbox, atomic revoke, and expiry claim; enforce unique active peer and generation foreign keys.
- [ ] Add events and tests for Ready-only allocation, idempotent revoke, stale generation fencing, and no private-key persistence.
- [ ] Run core/PostgreSQL tests and commit.

### Task 2: Keypair and One-Time Profile Service

**Files:** `internal/ingress/profile.go`, `internal/ingress/profile_test.go`, config additions and secret-independent tests.

- [ ] Generate Curve25519 WireGuard keypairs and deterministic fingerprint; validate public keys and client addresses.
- [ ] Build a profile containing gateway public key, endpoint, client address, AllowedIPs, DNS and expiry without persisting the private key.
- [ ] Add single-use download token hashing/consumption and tests for replay returning `410` semantics.
- [ ] Run ingress unit tests and commit.

### Task 3: Helper Contract and Real Host Adapter

**Files:** `internal/ingress/helper.go`, `internal/ingress/unix_helper.go`, `internal/ingress/wireguard_linux.go`, `internal/ingress/nft_linux.go`, adapter tests.

- [ ] Define versioned typed Apply/Observe/Revoke requests over a Unix socket and operation result schema.
- [ ] Implement Linux WireGuard interface/peer operations using netlink or `wg` tooling with explicit capability errors.
- [ ] Implement route and nftables allow rules scoped to gateway/client/Sandbox CIDRs; reject cross-Sandbox rules.
- [ ] Add fake-helper contract tests and privileged host tests that verify peer/rule convergence and cleanup.
- [ ] Run adapter tests and commit.

### Task 4: Lease Workflow and River Jobs

**Files:** `internal/workflow/access.go`, `internal/infra/jobs/access.go`, dispatcher/client wiring, daemon registration.

- [ ] Implement create workflow: Ready/generation validation, key/profile creation, lease persistence, helper apply, observed activation, and retry/failure transitions.
- [ ] Implement revoke and expiry workflows; ensure late apply results cannot reactivate revoked or destroyed leases.
- [ ] Add River jobs, durable intents, bounded retry, and helper reconciliation loop; wire workers into `cyberfieldd`.
- [ ] Test transient helper failure, permanent capability failure, expiry, idempotency and generation fencing; commit.

### Task 5: Access API and OpenAPI

**Files:** `internal/api/access.go`, `internal/api/server.go`, `api/openapi.yaml`, API tests.

- [ ] Add `POST /v1/sandboxes/{sandbox}/access-leases`, `GET /v1/access-leases/{lease}`, `POST /v1/access-leases/{lease}/revoke`, and one-time profile download.
- [ ] Return `202` while configuring, expose safe projections only, and return `410` for consumed/expired profile tokens.
- [ ] Add auth/ownership hooks, error mappings and OpenAPI contract tests; commit.

### Task 6: Destroy and Reconciliation Integration

**Files:** `internal/workflow/destroy.go`, access repository/workflow, metrics/docs.

- [ ] Make Sandbox destroy revoke all active leases before provider cleanup; block terminal destroy until helper confirms peer/rule absence.
- [ ] Add expiry reconciliation and orphan peer cleanup without deleting unknown resources.
- [ ] Add bounded metrics for lease state, helper operation result and reconciliation age; commit.

### Task 7: Real Single-Host Ingress Gate

**Files:** `scripts/single-host/ingress-gate.sh`, `Makefile`, operations docs.

- [ ] Require explicit Sandbox ID and runtime endpoint/token; refuse unsafe or unavailable prerequisites.
- [ ] Create a lease, download the one-time profile, verify second download fails, connect with WireGuard tooling, and test access to the assigned Sandbox CIDR.
- [ ] Verify another Sandbox CIDR is rejected, revoke the lease, confirm peer/rule absence, and verify Sandbox destroy also revokes access.
- [ ] Run `go test ./...`, privileged ingress gate, and document exact commands/results; commit.

## Completion Checklist

- [ ] No private key, token, or Sandbox/team identifier appears in logs or metrics labels.
- [ ] Real single-host gate passes without converting missing capabilities into skip/pass.
- [ ] All focused and repository tests pass.
