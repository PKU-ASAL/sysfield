# Production Ingress and Connections Implementation Plan

**Goal:** Deliver an API-driven competition connection product backed by a deployable privileged Ingress Agent, durable Access Lease workflows, one-time profiles, and automatic profile rotation.

**Architecture:** `cyberfieldd api` and `cyberfieldd worker` remain unprivileged control-plane processes using PostgreSQL/River. `cyberfield-ingress` is the only privileged node process and owns WireGuard, host routing, and firewall reconciliation through a constrained Unix-socket protocol. Product-facing Connection APIs bind one stable Assignment connection to a replaceable current Access Lease.

**Tech Stack:** Go, PostgreSQL 16, River, WireGuard, nftables/iptables-nft, Unix sockets, systemd, Docker Compose, POSIX shell.

## Global Constraints

- Runtime API and worker processes must never execute `ip`, `wg`, `nft`, or `iptables` directly when an agent socket is configured.
- Competition users receive only a one-time complete profile download flow.
- Replacing a profile must not mutate or recreate the Sandbox.
- A replacement Lease becomes active before the old Lease is durably revoked.
- Privileged setup occurs once at deployment; ordinary connection operations require no sudo.

### Task 1: Stabilize and regress the real ingress slice

- Run format, unit, race, PostgreSQL integration, shell, and build checks.
- Add regression coverage for PostgreSQL inet parsing, helper restart revoke input, exact forwarding rules, and non-fatal periodic reconciliation.
- Update ingress operations documentation with the verified namespace gate.

### Task 2: Deployable Ingress Agent

- Add private-key file, gateway address, listen port, socket path, socket mode/group, and reconcile interval configuration.
- Make agent startup configure WireGuard key/address/port and firewall idempotently.
- Add agent health/readiness over the Unix socket.
- Add hardened systemd unit and Docker Compose profile using host networking and `CAP_NET_ADMIN`.

### Task 3: Connection domain and persistence

- Add a stable Connection aggregate keyed by Assignment with current/pending Lease IDs, state, expiry, and optimistic version.
- Add PostgreSQL migration, repository implementation, and concurrency constraints.
- Keep Access Lease as the replaceable low-level networking resource.

### Task 4: One-time competition profile API

- Add product endpoints to create/get/revoke a Connection and issue/consume one-time profile tokens.
- Hide client-public-key mode from competition endpoints while retaining the low-level capability internally.
- Bind authorization and audit subjects to Team, Assignment, and Connection.

### Task 5: Durable profile rotation

- Create a replacement Lease, wait for active, atomically promote it to current, then enqueue old-Lease revoke.
- Add idempotency keys, concurrent-rotate exclusion, timeout compensation, and failure states.
- Verify Sandbox generation, topology, services, and Canary remain unchanged.

### Task 6: Operations and external validation

- Add admin list/revoke/retry endpoints and Prometheus metrics.
- Extend Compose and operations docs for API, worker, agent, PostgreSQL, keys, and upgrades.
- Run concurrent Connection rotation, agent restart reconciliation, external Runner, expiry, and cross-Sandbox isolation gates.
