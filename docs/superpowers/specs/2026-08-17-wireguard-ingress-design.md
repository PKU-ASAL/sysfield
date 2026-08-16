# WireGuard Ingress Design

## Goal

Provide a real, revocable WireGuard ingress path from an external Runner to its
assigned Sandbox while keeping CyberField responsible for leases and policy,
and isolating privileged host networking in a replaceable helper.

## Boundaries

CyberField owns Access Lease lifecycle, Sandbox association, client public key,
profile issuance metadata, expiry, revocation intent, and helper desired state.
It never stores client private keys. The `cyberfield-ingress` helper owns the
WireGuard interface, peers, routes, nftables rules, and observed host state.
Sysbox remains responsible for topology creation and execution; CyberField does
not modify Sysbox.

The helper runs with only the network capabilities required to manage the
configured WireGuard interface. The API/worker process uses a Unix socket to
submit typed operations and query observed state. Missing WireGuard kernel or
netlink support is a hard error; the API never returns a fake successful
profile.

## Access Lease Lifecycle

```text
Requested -> Configuring -> Active -> Revoking -> Revoked
                  |              |
                  +------------> Failed
```

Only a `Ready` Sandbox generation can receive a lease. A lease is scoped to one
Sandbox and generation, has an expiry and an explicit revocation timestamp,
and is unique for its active client peer. Repeated revoke is idempotent.
Expired leases are reconciled through the same helper deletion path. Sandbox
destroy first revokes all active leases and waits for helper confirmation; a
destroy failure leaves both isolation and access resources reserved.

## Key and Profile Handling

CyberField generates a client keypair when an access lease is created. The
private key is returned exactly once in a downloadable WireGuard profile and is
never persisted or logged. PostgreSQL stores only the client public key and a
non-secret key fingerprint. A lost profile requires revoking the lease and
creating a new one.

The gateway private key is provisioned outside the API response and loaded by
the helper. The endpoint is explicit in production (`host:port`) and may use a
loopback endpoint in single-host mode. `AllowedIPs` contains only the gateway
address and the assigned Sandbox CIDR; peers cannot reach other Sandbox CIDRs.

## Helper Contract

The Unix-socket protocol is versioned and idempotent:

```text
ApplyPeer(lease_id, sandbox_id, client_public_key, client_address,
          sandbox_cidr, expires_at) -> operation_id
Observe(operation_id) -> pending|applied|failed + observed peer/rules
RevokePeer(lease_id) -> operation_id
```

Apply is rejected when the requested CIDR or ownership does not match the
Sandbox lease. The helper applies WireGuard peer state, forwarding route and
nftables allow rules as one converged operation, then reports actual state.
CyberField marks the lease `Active` only after observation confirms all pieces.
Revoke removes the peer and rules, verifies absence, then permits `Revoked`.

## API

```text
POST /v1/sandboxes/{sandbox}/access-leases
GET  /v1/access-leases/{lease}
POST /v1/access-leases/{lease}/revoke
```

The create response is `202 Accepted` while helper configuration is pending;
the one-time profile is available only after the lease becomes active. A
separate profile download endpoint uses a short-lived single-use token and
returns `410 Gone` after consumption or expiry.

## Failure and Recovery

- Helper transport errors are retried through River with bounded backoff.
- Permanent policy, ownership, or kernel capability errors move the lease to
  `Failed` and do not expose a profile.
- Reconciliation compares desired leases with observed helper peers and
  removes unowned or expired peers.
- A late helper result is fenced by lease ID and generation; it cannot activate
  a revoked or destroyed Sandbox.
- Metrics use bounded labels only: operation type, result class, and state.

## Verification

Unit and contract tests cover key non-persistence, profile one-time use,
AllowedIPs isolation, idempotent apply/revoke, generation fencing, expiry, and
failure transitions. A real single-host gate creates an access lease for a
retained Ready Sandbox, imports the generated profile with `wg-quick` or
equivalent, verifies connectivity to that Sandbox and rejection of a second
Sandbox CIDR, revokes the lease, confirms peer/rule absence, and then destroys
the Sandbox.
