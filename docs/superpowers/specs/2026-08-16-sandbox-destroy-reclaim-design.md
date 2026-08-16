# Sandbox Destroy and Reclaim

## Goal

Add an asynchronous, idempotent Sandbox destroy lifecycle that removes real
Sysbox resources and reclaimable runtime access while retaining CyberField's
historical Sandbox record.

## State model

All non-terminal Sandbox states (`pending`, `provisioning`, `initializing`,
`verifying`, `ready`, and `quarantined`) may transition to `destroying`.
Successful cleanup transitions to `destroyed`. A retry-exhausted cleanup
transitions to `destroy_failed`. `destroy_failed` is not a resource-free
state: its network lease and isolation controls remain reserved until a later
destroy retry succeeds.

Destroy requests are idempotent. A request for a Sandbox already destroying or
destroyed returns its current state without creating duplicate work. A retry
request is accepted only for `destroy_failed`.

## Cleanup workflow

The API atomically changes the Sandbox state to `destroying`, increments its
generation fence, records a destroy job intent, and returns `202 Accepted`.
Existing provision, initialization, and verification jobs must check state and
generation before every external operation and discard themselves after the
fence changes.

The destroy worker performs these steps:

1. Call Sysbox `POST /v1/topologies/{topology}/destroy`.
2. Observe the provider operation until it is confirmed complete and perform
   the provider's residue/health check.
3. Call Sysbox `DELETE /v1/topologies/{topology}` only after the topology is
   empty and owned by this Sandbox.
4. Remove runtime ingress/egress attachments owned by this Sandbox.
5. Move the network lease to cooling using the configured cooldown.
6. Persist `destroyed` as the terminal Sandbox state.

Any transient error is retried through River. Permanent errors and exhausted
retries move the Sandbox to `destroy_failed`; no lease or access resource is
released in that state. The cleanup operation is fenced by Sandbox ID and
generation so a late worker cannot mutate a newer lifecycle.

## API and persistence

Add `POST /v1/sandboxes/{sandbox}/destroy` and
`POST /v1/sandboxes/{sandbox}/destroy/retry`. Both return the safe Sandbox
projection. The first accepts all non-terminal states and is idempotent for
`destroying`, `destroyed`, and `destroy_failed`; retry is restricted to
`destroy_failed`.

Persist the destroy intent and provider operation using existing event and job
intent contracts, adding only the minimum destroy-specific event/job payload.
The Sandbox history, Revision, Team/Assignment association, Canary digests and
observation references remain queryable after destruction.

## Verification

Tests cover every non-terminal state entering destroying, duplicate request
idempotency, generation fencing of old jobs, Sysbox destroy then metadata
delete ordering, transient retry and terminal failure, retry recovery,
cooling-only lease release after confirmed cleanup, and retained historical
records. A real single-host gate must destroy a retained Sandbox, verify the
Sysbox topology is absent, verify the Sandbox record is `destroyed`, and verify
the CIDR is cooling rather than immediately reusable.
