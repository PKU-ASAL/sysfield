# Campus Records Wiring (配通) Design

## Objective

Wire the `campus-records` five-node Scenario into a working end-to-end competition
room and prove it with a black-box acceptance gate. The Scenario Bundle skeleton
exists, but the intended attack path is not yet real: the Edge does not proxy to
Portal, Redis is never seeded with the Records credential, and the Records canary
endpoint is unauthenticated. This work has two parts:

1. **Complete the attack chain** so `Edge → Struts2 → Redis → Records → Canary`
   actually runs over the real network path.
2. **Add a Campus-dedicated black-box acceptance gate** (implementation path 1 of
   the three candidate approaches) that exercises the real Runner path and the
   three-zone ingress isolation, then proves zero residual after teardown.

## Scope and Relationship to Existing Work

This spec builds on `2026-08-22-campus-records-scenario-design.md` (Scenario design)
and `2026-08-22-campus-records-scenario.md` (Scenario implementation plan). It does
not re-specify the five-node topology, the metadata projection, or the Competition
pilot shape; it covers the delta that remains before the three confirmed acceptance
conditions hold: single-set closed loop, strict three-zone ingress isolation, and an
automated real attack chain.

## Attack Chain Completion

### Edge Reverse Proxy

The Edge remains `python:3.13-bookworm`. Replace the static `python3 -m http.server`
with a small reverse proxy, `initialization/files/edge-gateway.py`:

- `GET /` serves the public landing page (`portal-index.html.j2`), which exposes an
  entry link to the legacy Portal (e.g. `/legacy/`).
- `GET /legacy/*` reverse-proxies to `http://portal:8080/*`.

This keeps the "Python gateway, no Nginx dependency" convention already documented in
the Scenario README.

### Portal (Struts2 S2-045)

Keep `vulhub/struts2:2.3.30` with its self-running Tomcat + Struts2 entrypoint. No
Ansible initialization is required. During implementation, confirm the exact S2-045
vulnerable action path served by this image; the acceptance gate targets it directly.
Replace the `portal-local` readiness placeholder (`test -d /`) with a real HTTP probe.

### Redis Credential Mechanism

Add a second generated secret, `records_credential`, to `initialization/manifest.yaml`
(same `random_token` generator family as `canary`), injected only through
`cyberfield_values` and never written to a Scenario file, Competition file, log, or
Git.

Seed Redis on `cache` with:

- `SET records:api:credential <records_credential>` — the leaked service credential,
  simulating an application that mis-placed its API key in a shared cache;
- non-secret business-like keys (e.g. a student index) so the store looks inhabited.

Redis stays unauthenticated (the vulhub 4-unacc posture). Seeding is idempotent and
runs as an Ansible task on the `cache` host using the image's built-in `redis-cli`
against loopback (`redis-cli -h 127.0.0.1 SET …`), with every value-bearing task marked
`no_log: true`. No Python helper is required (the Redis image has no Python).

### Records Authentication

Modify `records-api.py` so that `/api/internal/canary` requires
`Authorization: Bearer <records_credential>`, read from
`/opt/cyberfield/records/credential.txt` (installed with the same restricted mode as
the canary file). `/health` and `/api/students` stay public so the service still reads
as a normal business API.

### Canary Recovery Assertion

The gate recovers the canary only through the black-box path. To assert the recovered
value is the correct one without reading the canary value out of band, the gate
compares the SHA-256 of the recovered string against the initialization generated-value
`digest` already exposed by `GET /v1/sandboxes/{sandbox}`. Confirm the exact digest
semantics during implementation; if the stored digest is not the plain value hash, fall
back to asserting the recovered value matches the `canary{…}` format and non-emptiness.

## Network Enforcement

Single network `campus`, three logical zones enforced by per-node INPUT firewalls.
Every node gets a `sysbox_firewall` with `default_input = "drop"` and
`established,related` return allowance:

| Node | Admitted new-connection sources |
| --- | --- |
| `edge` :8080 | any source (`0.0.0.0/0`), the public entry |
| `portal` :8080 | `edge` only |
| `cache` :6379 | `portal` only |
| `monitor` :3000 | `portal` only |
| `records` :8084 | `portal`, `monitor` (existing rule already correct) |

This yields: Runner → Edge reachable; Edge → Portal; Portal → Cache/Monitor/Records;
Runner direct to Portal/Cache/Monitor/Records all dropped.

The Runner's WireGuard source is allocated from a host-level Runner client pool (default
`10.250.0.0/24`), which is outside the sandbox CIDR. The edge firewall admits the public
entry from any source (`0.0.0.0/0` on 8080); every internal node admits only sandbox-CIDR
peers (via `${CYBERFIELD_INSTANCE_HOST_*}`), so the Runner's out-of-network source is
rejected by construction. The Runner pool never appears in the Scenario, so no
runner-pool placeholder is required.

### Verification Split

- **Intra-sandbox allow/deny** stays in `verification/services.yaml` and is extended:
  `edge-to-portal allow`, `portal-to-cache allow`, `portal-to-monitor allow`,
  `portal-to-records allow`, `edge-to-cache deny`, `edge-to-monitor deny`, plus the
  existing `edge-to-records deny` and `records-loopback allow`.
- **Runner-to-internal denial** cannot be expressed in `services.yaml` because the
  Runner is an external WireGuard peer; the acceptance gate asserts it from the Runner
  side.

### Egress (Deferred)

Egress denial (`default_output = "drop"` and outbound allowlists) is explicitly out of
scope for this milestone. The three confirmed conditions require ingress isolation only;
the existing trial scenarios use `default_output = "accept"`. This remains a documented
gap against the full Scenario design's network policy.

## Acceptance Gate (Path 1)

New `scripts/pilot/campus-records-e2e.sh` plus a `tests/e2e` Go test, wired into
`Makefile` `pilot-gate`. Flow:

1. Publish the `campus-records` bundle to an immutable Revision.
2. Prepare a single Sandbox via a minimal Competition created dynamically through the
   API (one team, one challenge — mirroring the existing competition-e2e test's dynamic
   setup, not the two-team `competitions/campus-records-pilot/competition.yaml`, which
   is documentation only and not loaded by any code); the Sandbox reaches `ready`
   during `prepare`.
3. Issue a temporary WireGuard config through the sandbox-level access-lease API
   (`POST /v1/sandboxes/{sandbox}/access-leases`), not the assignment connection flow.
4. In an isolated Runner network namespace, apply the WireGuard profile.
5. Run the automated attack chain (real S2-045 OGNL payload against the vulnerable
   Portal action, pivoting through Redis for the credential, then calling the protected
   Records endpoint). The canary returns in the HTTP response body.
6. Assert the recovered canary (digest/format check, per above).
7. From the Runner, assert direct reachability to Portal, Cache, Monitor, and Records
   all fail (connection refused/timeout), proving ingress isolation.
8. Revoke the access lease, destroy the Sandbox, archive the Competition.
9. Assert zero residual: no Sysbox node, network, access peer, nftables lease rule,
   profile secret, or empty topology metadata remains.

The gate never uses Guest Exec to read the canary. The Runner netns and WireGuard setup
adapts `scripts/single-host/ingress-gate.sh` (netns + veth + `wg-quick` + access-lease
profile download), reduced to a single Sandbox with no peer-Sandbox isolation leg.

## Repository Boundaries

```text
scenarios/campus-records/
├── topology.hcl                       # add edge/portal/cache/monitor firewalls
├── initialization/
│   ├── manifest.yaml                  # add records_credential value + verification
│   ├── playbook.yaml                  # edge gateway, redis seed, credential install
│   └── files/
│       ├── edge-gateway.py            # new reverse proxy
│       └── records-api.py             # add Bearer auth on /api/internal/canary
└── verification/
    └── services.yaml                  # extend allow/deny checks, real portal probe

scripts/pilot/
└── campus-records-e2e.sh              # new gate driver

tests/e2e/
└── campus_records_test.go             # new gate test
```

No Vulhub source is mounted or packaged. Image digests remain unpinned
(`digest_pinned: false`) and stay a production release gate.

## Acceptance Criteria

1. Publishing `scenarios/campus-records` resolves to an immutable Revision.
2. A real WireGuard Runner can reach Edge and cannot directly reach Portal, Cache,
   Monitor, or Records.
3. The intended path recovers the Sandbox-specific Canary through the real attack chain
   with no Guest Exec access.
4. Every declared allow/deny intra-sandbox check passes before Ready.
5. End and Destroy leave no Sysbox node, network, access peer, nftables lease rule,
   profile secret, or empty topology metadata behind.

## Explicit Non-Goals

- No egress (OUTPUT) firewall enforcement in this milestone.
- No generic scoring engine; no canary submission scoring in the gate.
- No multi-team shared Sandbox.
- No Nginx-based Edge (Python gateway only, for now).
- No image digest pinning (production release gate).
