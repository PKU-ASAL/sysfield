# Pilot Production Completion Design

## Goal

Complete the two-team, two-challenge pilot as a truthful, recoverable product
workflow. Completion means four exclusive Sandboxes are created from immutable
Revisions, verified with real service and network probes, assigned atomically,
accessed by real WireGuard Runners, judged through Canary submissions, and
fully reclaimed through durable lifecycle operations.

This document supplements the original pilot design. Where the existing
implementation is weaker, this document is authoritative.

## Non-Negotiable Invariants

1. A provider side effect never occurs before CyberField persists its owner,
   Sandbox identity, generation, attempt, and cleanup target.
2. A replacement uses a new attempt-scoped Sandbox ID. It never reuses a
   Sandbox selected by another attempt or Competition.
3. Competition lifecycle commands, idempotency result, audit record, and
   durable job intent commit in one PostgreSQL transaction.
4. API and Worker processes never execute host networking or provider commands
   directly. They use Ingress Agent and Sysbox public APIs.
5. `ready` means topology, initialization, Canary, declared services, and
   declared allow/deny network checks all passed. A repeated state lookup is
   not a verifier.
6. Preflight is computed by CyberField from Catalog, Sysbox, address-pool, and
   deployment evidence. An administrator cannot upload a fabricated passed
   report.
7. Cleanup completion requires provider resources, topology metadata, network
   leases, Access Leases, Ingress peers/rules, and generated secret state to be
   terminal. Database state alone is insufficient evidence.
8. Failed immutable Revisions are never overwritten or thawed. An aborted
   Competition remains auditable; corrected Revisions use a new Competition.

## Attempt-Scoped Sandbox Allocation

Preparation no longer calls generic `PrepareScenario(revision, replicaCount)`
from a Worker. `BeginPreparation` allocates all four first attempts in the same
transaction that freezes the preparation matrix:

- deterministic Sandbox ID from preparation ID, item ID, and attempt;
- Sandbox row in `pending`;
- active network lease;
- `preparation_attempts` row;
- `preparation_cleanup_targets` row;
- `provision_sandbox` job intent;
- `prepare_competition_item` job intent.

The Competition Runner only observes the already-bound Sandbox. Replacement
first retires and destroys the old attempt, then transactionally allocates a
new attempt-scoped Sandbox and re-arms the item workflow. A crash cannot leave
an unowned topology or an unknown cleanup target.

## Abort And Cleanup Lifecycle

Competition adds `aborting` and `aborted`; Preparation adds the same states.

```text
preparing | failed -> aborting -> aborted -> archived
```

Ready or running Competitions cannot use Abort; they use End and Destroy.
Aborted Competitions cannot retry or change their frozen Challenges.

`POST /v1/admin/competitions/{competition}/preparations/{preparation}/abort`
accepts expected Competition and Preparation versions plus a bounded reason.
The PostgreSQL transaction:

1. locks Competition, Preparation, items, and attempts in stable order;
2. validates the state/version and request digest;
3. fences item and replacement writes by moving parents to `aborting`;
4. snapshots every current and historical attempt as a cleanup target;
5. creates one `abort_competition_preparation` outbox intent;
6. writes the audit event and idempotent command result.

The River coordinator reloads targets and delegates each Sandbox transition to
the generic Sandbox destroy service. It never calls Sysbox directly. It waits
for every target to become `destroyed` or proved `absent`, verifies leases and
Ingress residue are gone, then atomically completes both aggregates.

`destroy_failed`, generation mismatch, or ambiguous legacy ownership moves the
abort operation to `blocked`. An explicit retry re-arms only blocked targets.

## Generic Sandbox Cancellation And Concurrency

A Sandbox with no provider handle, no provider instance key, and no provider
operation represents a target proven not to have crossed the provider
boundary. It can be cancelled transactionally: mark destroyed, release its
network lease, and close pending job intents without invoking Sysbox.

A Sandbox with a handle or ambiguous operation always reconciles through the
provider. Sysbox topology metadata created before plan/apply is deleted without
requiring an Agent capable of running the full topology. Provider destroy must
distinguish metadata-only cleanup from resource destroy.

Provider mutation is guarded by a PostgreSQL advisory lock or durable
execution lease keyed by Sandbox ID. Process-local mutexes remain an
optimization, not the cross-Worker correctness boundary.

## Legacy Recovery

Migration 021 creates abort operations and cleanup targets. Existing attempts
with a persisted Sandbox identity are backfilled directly.

For the known legacy algorithm only, recovery may infer
`<revision-id>-<team-ordinal>` when all of these are true:

- the candidate Revision matches the frozen Challenge;
- its creation time is not older than the Preparation;
- no Assignment, attempt, or cleanup target owns it elsewhere;
- its original generation is uniquely recoverable from Sandbox and lease
  history.

Ambiguous candidates block cleanup. No wildcard deletion by Revision is
allowed.

## Truthful Preflight

The public command becomes `POST .../preflight/run`. The request contains only
the expected frozen version. CyberField computes and persists the report.

The evaluator checks:

- immutable Bundle parse and digest;
- Sysbox validate and plan for both Revisions;
- one online Agent with Docker, Firecracker, libvirt, network, tap, veth,
  guest-exec, and guest-file capabilities;
- fresh inventory for KVM, libvirt, Firecracker, Docker, required tools,
  artifacts, CPU, memory, and disk;
- four network CIDRs and four Runner client addresses;
- reserved CIDR and policy compatibility;
- recent guest execution/file acceptance evidence;
- certified resource envelope matching the normalized plan.

Failures are bounded `{name,class,challenge_id,action}` values. Responses never
contain host paths, credentials, provider handles, or raw provider errors.

## Scenario Verification

`scenario.yaml` explicitly references one strict verification manifest. The
Catalog validates it at publication and includes it in the immutable Bundle
digest.

```yaml
verification: verification/checks.yaml
```

The manifest contains bounded `service_checks` and `network_checks`.

- Service checks execute an argv on the declared target node and require the
  declared exit code.
- Network checks declare a bounded HTTP port/path and resolve the target node
  address through Sysbox `GET /v1/topologies/{topology}/nodes/{node}`. CyberField
  generates a fixed absolute `/usr/bin/curl` argv; Bundle authors cannot supply
  the network command, exit code, or arbitrary failure matcher.
- `allow` succeeds only when the connection and application response succeed.
- `deny` runs only after the same HTTP endpoint succeeds against the target's
  PrimaryIP from the target node. It accepts only the platform-defined curl
  outcomes `connection_refused` or `timeout`; missing tools and other failures
  fail closed.

The generic `internal/scenarioverify` package owns parsing and execution. The
Competition Runner consumes only this interface:

```go
type ScenarioVerifier interface {
    VerifyServices(context.Context, string, int64) error
    VerifyNetwork(context.Context, string, int64) error
}
```

The trial Bundles run real services. `trial-small` has routed gateway,
application, and database zones with explicit allow and deny paths.
`trial-mixed` has edge, public, application, data, and legacy zones and proves
Docker-to-Firecracker, Docker-to-libvirt, and Firecracker-to-libvirt traffic.

Libvirt GuestExec and GuestFiles use its existing SSH connection and are
registered by Sysbox. Cloud-init injects a deployment-owned public key and
configures the declared addresses. Private key material remains outside the
Bundle.

## Durable End, Destroy, And Archive

End is an intent-driven workflow. Authorization closes before Lease revocation
starts, preventing a new Connection race. The Worker revokes all active and
pending Assignment Connections and completes End only when the Ingress Agent
reports convergence.

Destroy enumerates selected Assignments and every Preparation attempt. It
delegates to generic Sandbox destroy and verifies:

- all Sandboxes destroyed;
- all original network leases released;
- all Access Leases revoked;
- no Ingress peer, nftables rule, route, namespace, or operation remains;
- generated values are retired and secret payloads removed according to
  retention policy;
- Sysbox owned topology metadata and operations are absent.

Archive is permitted only after cleanup evidence is complete. Audit,
Submission, CanaryAssignment identity, and Observation metadata remain.

## Deployment And Operations

Docker Compose deploys PostgreSQL, API, Worker, and Ingress Agent. Sysbox API
and Agent remain external services but the CyberField deployment gate verifies
their exact protocol, capabilities, inventory, and artifact prerequisites.

No recurring business operation requires sudo. Host privilege is granted once
to Ingress Agent and Sysbox Agent. Startup scripts use condition-based health
checks, print bounded actionable diagnostics, and refuse to start a pilot when
the configured Agent cannot schedule both Revisions.

## Completion Evidence

Completion requires all automated gates plus one real privileged pilot:

1. two immutable Revisions validate and plan as 3 Docker and 6 Docker +
   3 Firecracker + 1 libvirt;
2. two Teams and two Challenges produce four exclusive Ready Sandboxes;
3. 18 Docker, 6 Firecracker, and 2 libvirt nodes run real declared services;
4. four Assignments commit atomically;
5. four real Runner profiles enforce target-only access and Egress policy;
6. one-time download and rotate revoke old Leases without changing Sandbox;
7. Canary accepted, invalid, duplicate, wrong-owner, and retired-generation
   behavior is verified;
8. one mixed item replacement creates a new Sandbox ID and only that item
   changes;
9. API, Worker, Ingress Agent, Sysbox Agent, and PostgreSQL restarts create no
   duplicate topology or lost state;
10. End, Destroy, Abort, and Archive leave no owned runtime residue;
11. metrics and audit records explain state, bounded failure, queue age, and
    cleanup without exposing secrets;
12. `make release-gate`, race tests, vet, OpenAPI validation, and the privileged
    pilot gate pass.
