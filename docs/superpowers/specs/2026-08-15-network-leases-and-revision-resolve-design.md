# Network Leases and Revision Resolve

## Goal

Replace deterministic-but-non-global Sandbox network addressing with durable,
database-backed leases, and prevent the single-host milestone script from
publishing a Revision that it will later reject.

## Network lease design

CyberField owns allocation of per-Sandbox IPv4 `/24` networks from a configured
address space, initially `10.0.0.0/8`. A lease is infrastructure metadata, not a
competition or canary concept. The renderer consumes the leased CIDR and never
derives it from the Sandbox ID.

The persistence model contains the Sandbox identity, generation, provider,
address space, subnet CIDR, state (`active` or `cooling`), creation time and
release time. The database enforces uniqueness for provider, address space and
subnet CIDR. Allocation and Sandbox/job-intent creation happen in one
transaction; retries for the same Sandbox generation return its existing
lease. Exhaustion is reported as a stable capacity error.

Only explicit Sandbox destruction releases a lease. Quarantined, failed or
temporarily unavailable Sandboxes retain it. A released lease remains in
cooling for a configurable period, defaulting to ten minutes, before it can be
selected again. This protects against delayed Docker/Sysbox network cleanup.
The allocator is exposed through a neutral repository/port so future hosts,
address spaces or Kubernetes providers do not change workflow semantics.

Existing revisions created before the migration keep their current rendered
metadata until recreated or explicitly assigned a lease; migration must not
silently change live networks.

## Revision resolve design

Add a read-only scenario resolution operation that performs the same bundle
canonicalization and validation as publication, computes the prospective
scenario ID, source/bundle digests and Revision ID, and reports whether that
Revision already exists. It does not write a Revision or any related state.

Resolution and publication also perform a topology network preflight. The
preflight reads only `sysbox_network` CIDR declarations from HCL: the
`${CYBERFIELD_INSTANCE_CIDR}` value is the dynamic CyberField network, while
literal CIDRs are static topology networks. Static networks must be valid IPv4
prefixes, must not overlap one another, the CyberField allocation pool, or a
configured list of platform-reserved CIDRs. Unsupported CIDR expressions fail
closed; CyberField does not reimplement Sysbox's broader HCL semantics.

The allocation pool and reserved CIDRs are platform configuration, not
scenario data. This keeps CyberField responsible for cross-Sandbox leases,
Sysbox responsible for executing one rendered topology, and HCL responsible
for describing that topology.

Expose this through the API and CLI as `scenario resolve <bundle-dir>`. The
existing publish operation remains authoritative and idempotent. The
single-host milestone flow becomes:

1. Resolve the bundle without mutation.
2. If milestone state exists, compare its Revision ID with the resolved ID and
   fail before publication on mismatch.
3. If no state exists, publish and assert that the returned ID equals the
   resolved ID.
4. Prepare and validate the retained Sandboxes as today.

This eliminates unused Revisions without introducing destructive rollback.

## Errors and concurrency

Lease conflicts are handled by database uniqueness and transaction retries;
callers receive typed capacity/conflict errors rather than provider-specific
messages. Resolve and publish may race safely: publish remains idempotent, and
the milestone script verifies the returned identity. A resolve result is a
preview, not a reservation.

## Verification

Tests cover concurrent cross-Revision allocation, retry idempotency, cooling
period reuse, explicit-release semantics, pool exhaustion, renderer use of a
leased CIDR, resolve/publish identity agreement, and milestone mismatch with
no new Revision persisted. Existing single-host real-environment gates remain
required.
