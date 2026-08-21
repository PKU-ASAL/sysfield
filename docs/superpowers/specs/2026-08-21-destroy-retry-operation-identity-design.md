# Destroy Retry Operation Identity Design

## Purpose

Allow a failed Sandbox destroy to be explicitly retried without replaying the failed Sysbox run, while preserving idempotency for River redelivery, daemon restart, and ambiguous HTTP outcomes.

## Identity Model

CyberField uses two distinct identities:

- `InstanceKey` identifies the stable Sysbox topology being destroyed, such as `cf-box-g1`.
- `ExternalID` identifies one CyberField destroy attempt, such as `destroy:cf-box-g1:g2`.

The destroy attempt identity is derived deterministically from the topology and the Sandbox destroy generation. Re-delivering the same generation produces the same identity. An explicit destroy retry increments the Sandbox generation and therefore produces a new identity.

The same attempt identity is sent to Sysbox as the `Idempotency-Key`. Sysbox continues to treat one key as one immutable request result, including failed results.

## Provider Handle

The Sysbox provider handle persists the destroy operation key before any mutating Sysbox request. All later destroy phases retain it. This makes recovery independent of in-memory state and prevents code from recomputing an identity from incomplete context.

Existing handles without an operation key remain readable. Their legacy operation identity is the persisted `ProviderOperation.ExternalID`; legacy in-flight operations continue to reconcile, but a newly prepared destroy always writes the generation-specific key.

## Destroy Flow

1. `PrepareDestroy` validates the request and derives the generation-specific operation key.
2. It stores the key in both `ProviderOperation.ExternalID` and the provider handle without calling Sysbox.
3. CyberField persists the prepared operation.
4. `Destroy` reads the persisted key from the handle and sends it as Sysbox's `Idempotency-Key`.
5. Normal River redelivery reuses that key.
6. If the Sysbox response is ambiguous, reconciliation lists runs for the topology and selects only the run whose `operation_key` equals the persisted key.
7. If two consecutive lookups confirm no matching run, CyberField may repeat the POST with the same key.
8. A failed run remains failed. Only an explicit CyberField retry creates a new Sandbox generation and therefore a new Sysbox operation key.

## Compatibility And Failure Rules

- A prepared operation whose handle operation key disagrees with its `ExternalID` is rejected as a protocol error.
- Ambiguous reconciliation never adopts a destroy run from another generation.
- Legacy handles without a key use their persisted `ExternalID` for reconciliation; topology-only matching is retained only for legacy operation IDs that predate generation-specific identities.
- Metadata-only cleanup remains local to the adapter, but still receives a generation-specific `ExternalID` for consistent control-plane identity.
- Operation keys must satisfy Sysbox's existing 128-character limit. If the readable form exceeds it, CyberField uses `destroy:<sha256(topology + generation)>`; the exact derived value remains deterministic.

## Verification

Automated tests must prove:

- preparing the same topology and generation twice returns the same identity;
- different destroy generations return different identities;
- redelivery sends the same Sysbox idempotency key;
- an explicit retry does not replay a prior failed run;
- ambiguous reconciliation selects only the matching `operation_key`;
- legacy operations remain observable;
- metadata-only cleanup and existing destroy behavior remain intact.

The production validation then rebuilds CyberField, retries the currently blocked abort through the public API, verifies zero control-plane and host resource residue, and reruns the four-Sandbox competition E2E.
