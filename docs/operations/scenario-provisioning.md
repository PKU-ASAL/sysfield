# Scenario Provisioning Operations

This guide covers publishing one immutable scenario revision and provisioning Sysbox-backed sandboxes. Bundle-backed and legacy topology-only revisions both traverse the initialization lifecycle. See [Sandbox Initialization Operations](sandbox-initialization.md) for Bundle authoring, Ansible, generated values, verification, and key management.

## Inspect CyberField State

Use the public API or API-backed CLI. Do not edit PostgreSQL rows.

```bash
cyberfield sandbox list
cyberfield sandbox inspect <sandbox-id>
```

The current CLI exposes the sandbox ID and lifecycle state. The HTTP API additionally exposes the revision, provider, generation, version, and the provider operation's external ID, status, and error. Interpret states as follows:

- `pending`: the durable provision intent has not started yet.
- `provisioning`: the Worker is advancing or observing the persisted Sysbox operation.
- `initializing`: topology health passed and the durable initialization Worker is applying the Scenario Playbook. Legacy topology-only revisions take a no-op path through this state.
- `verifying`: initialization completed and declared command digests are being checked. Legacy revisions take a no-op path through this state.
- `ready`: topology health, initialization, and verification all succeeded. This is the only assignable state.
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

Provision, initialize, and verify jobs are durable River jobs. Temporary Sysbox, network, database, SecretStore, or Ansible failures are retried automatically with backoff. A safe operator retry is therefore:

1. Correct the external fault, such as restoring Sysbox API or Agent availability.
2. Restart or start `cyberfieldd worker` (or `cyberfieldd all`).
3. Inspect the sandbox until it becomes `ready` or `quarantined`.

If the Worker stopped after Sysbox accepted an apply, restart it normally. CyberField resumes from the persisted provider operation and observes the same run; it must not submit another topology, plan, or apply. If it stopped during initialization or verification, it resumes the same Sandbox Generation and reuses the same encrypted generated values.

Do not re-run scenario `prepare` as a retry mechanism. Prepare is idempotent for the same revision, but it is not an operator control for a failed job.

## Quarantine And Escalation

This milestone quarantines a sandbox automatically when:

- Sysbox reports a permanent protocol or configuration error;
- the provider operation fails;
- topology health is unhealthy;
- the immutable Bundle is missing, corrupt, or invalid;
- Ansible or provider coordinates fail permanently;
- verification repeatedly observes a digest mismatch;
- an ambiguous result lacks a stable recoverable operation; or
- a durable provision, initialize, or verify job exhausts its retry budget.

There is no public manual quarantine or unquarantine endpoint in this milestone. There are also no Lease, Judge, Team, Match, scoring, competition, or reset APIs. If state is inconsistent, stop assigning or exposing the sandbox, preserve CyberField and Sysbox diagnostics, and leave it quarantined. Do not change the state in PostgreSQL. Manual retry/unquarantine and destructive recovery require a later reconciliation API so ownership and audit events remain intact.

## Incident Checklist

1. Capture the sandbox ID and state from the CLI; capture revision, provider, generation, version, operation external ID, status, and error from the API when needed.
2. Derive and capture the deterministic topology name.
3. Check CyberField Worker logs for the same sandbox ID.
4. Check the corresponding Sysbox topology, plan, run, Agent, and health.
5. Restore transient dependencies and restart the Worker.
6. Confirm no duplicate topology, plan, or apply was created.
7. Escalate quarantined or inconsistent state without database edits.
