# Ingress Runner Gate Implementation Plan

**Goal:** Make the single-host ingress gate wait for durable lease transitions and validate a real WireGuard client namespace, Sandbox access, isolation, and cleanup.

**Architecture:** Keep orchestration in `scripts/single-host/ingress-gate.sh`. The script creates a lease, polls the API, imports the one-time profile with `wg-quick` inside a temporary network namespace, probes the target and second Sandbox, then revokes and cleans all resources.

**Tech Stack:** POSIX shell, curl, jq, iproute2, wireguard-tools, wg-quick, PostgreSQL/River-backed CyberField API.

## Global Constraints

- Require real `wg-quick`, `ip`, and `nsenter`/namespace tooling; never silently fall back to mocks.
- Clean only resources created by this gate, using a trap and explicit names.
- A lease must reach `active` before profile download and `revoked` before success.
- Cross-Sandbox access must fail; inability to prove this is a gate failure.

### Task 1: Durable gate lifecycle

**Files:** Modify `scripts/single-host/ingress-gate.sh`.

- Add `wait_lease_state` polling helper with timeout and diagnostic output.
- Poll after create and revoke; retain lease ID in failure messages.
- Consume profile only after `active`; verify second download returns 410.

### Task 2: Runner namespace connectivity

**Files:** Modify `scripts/single-host/ingress-gate.sh`.

- Create a unique network namespace and WireGuard config file.
- Run `wg-quick up` using `nsenter`/`ip netns exec`.
- Probe the target Sandbox HTTP service and second Sandbox service from that namespace.
- Tear down with `wg-quick down`, namespace deletion, and temporary file cleanup.

### Task 3: Verification and documentation

**Files:** Modify `docs/operations/ingress.md`.

- Document root/capability prerequisites, namespace test behavior, and failure diagnostics.
- Run shell syntax checks, unit tests, and the real gate on the prepared single-host environment.
