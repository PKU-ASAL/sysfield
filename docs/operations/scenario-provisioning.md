# Scenario Provisioning Operations

This guide covers the first CyberField milestone: publish one immutable scenario revision and provision two Sysbox-backed sandboxes. Lease, ingress, reset, and manual quarantine APIs are not part of this milestone.

## Inspect CyberField State

Use the public API or API-backed CLI. Do not edit PostgreSQL rows.

```bash
cyberfield sandbox list
cyberfield sandbox inspect <sandbox-id>
```

The current CLI exposes the sandbox ID and lifecycle state. The HTTP API additionally exposes the revision, provider, generation, version, and the provider operation's external ID, status, and error. Interpret states as follows:

- `pending`: the durable provision intent has not started yet.
- `provisioning`: the Worker is advancing or observing the persisted Sysbox operation.
- `ready`: the Sysbox run completed and the topology health check passed.
- `quarantined`: CyberField detected a permanent error, unhealthy topology, or exhausted retry budget. The instance must not be used.

Record the API-visible `external_id`, status, and error when escalating an incident. Provider handles and instance keys are intentionally not exposed by the first-milestone public API; do not query PostgreSQL to retrieve them.

## Locate The Sysbox Operation

CyberField names the Sysbox topology deterministically:

```text
cf-<sandbox-id>-g<generation>
```

Use that name in the Sysbox API or its administrative tooling to inspect the topology, stored plan, run, Agent, and health. Compare Sysbox findings with the deterministic topology name and the external operation ID exposed by CyberField. Detailed plan/run coordinates remain Sysbox-side diagnostics in this milestone.

CyberField owns workflow state; Sysbox owns topology execution state. Do not repair an incident by replacing the CyberField provider handle or by creating a second topology manually.

## Retry A Transient Failure

Provision jobs are durable River jobs. Temporary Sysbox, network, or database failures are retried automatically with backoff. A safe operator retry is therefore:

1. Correct the external fault, such as restoring Sysbox API or Agent availability.
2. Restart or start `cyberfieldd worker` (or `cyberfieldd all`).
3. Inspect the sandbox until it becomes `ready` or `quarantined`.

If the Worker stopped after Sysbox accepted an apply, restart it normally. CyberField resumes from the persisted provider operation and observes the same run; it must not submit another topology, plan, or apply.

Do not re-run scenario `prepare` as a retry mechanism. Prepare is idempotent for the same revision, but it is not an operator control for a failed job.

## Quarantine And Escalation

This milestone quarantines a sandbox automatically when:

- Sysbox reports a permanent protocol or configuration error;
- the provider operation fails;
- topology health is unhealthy;
- an ambiguous result lacks a stable recoverable operation; or
- the durable provision job exhausts its retry budget.

There is no public manual quarantine or unquarantine endpoint in this milestone. If state is inconsistent, stop assigning or exposing the sandbox, preserve CyberField and Sysbox diagnostics, and leave it quarantined. Do not change the state in PostgreSQL. Manual retry/unquarantine and destructive recovery require a later reconciliation API so ownership and audit events remain intact.

## Incident Checklist

1. Capture the sandbox ID and state from the CLI; capture revision, provider, generation, version, operation external ID, status, and error from the API when needed.
2. Derive and capture the deterministic topology name.
3. Check CyberField Worker logs for the same sandbox ID.
4. Check the corresponding Sysbox topology, plan, run, Agent, and health.
5. Restore transient dependencies and restart the Worker.
6. Confirm no duplicate topology, plan, or apply was created.
7. Escalate quarantined or inconsistent state without database edits.
