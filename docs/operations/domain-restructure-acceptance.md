# Domain Restructure Acceptance

Date: 2026-08-18

The domain-oriented repository restructure at commit `6610adc` was validated against the existing single-host production deployment before competition-specific development began.

## Automated Gates

- `go test ./...`: passed
- `go test -race ./...`: passed
- `go vet ./...`: passed
- Ansible connection plugin: 37 tests passed
- `make release-gate`: passed, including builds, contracts, E2E packages, integration packages, shell syntax, and Compose configuration
- Historical PostgreSQL migration files: byte-identical SHA-256 values after relocation
- Architecture gates: legacy packages absent, dependency restrictions passed, and all production Go files below the 700-line hard limit

## Live Deployment

The private Compose deployment was rebuilt in place. PostgreSQL, API, Worker, and Ingress Agent all became healthy while retaining the existing two Ready Sandboxes.

Recovery checks passed for independent API, Worker, and Ingress Agent restarts. During a bounded PostgreSQL outage, the API health endpoint reported unavailable and recovered automatically after PostgreSQL returned. No control-plane process restart was required.

## Real Ingress Gate

An ephemeral privileged acceptance container ran the real Runner namespace gate through the public API:

- a one-time WireGuard profile was created and consumed;
- the Runner reached the assigned Sandbox service;
- a deliberately added route to another Sandbox remained blocked;
- access to a host-local service through the gateway remained blocked;
- the test Lease was revoked through the API.

Final cleanup checks found zero WireGuard peers, zero Runner namespaces, zero temporary Runner veth links, zero pending job intents, and only completed River jobs. All recorded Access Leases were terminal and revoked.

No private environment values, profile tokens, WireGuard keys, provider handles, deployment identity, or concrete resource identifiers are included in this record.
