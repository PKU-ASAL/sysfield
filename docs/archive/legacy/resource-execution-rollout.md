# Resource execution release and recovery

CyberField has one execution path: durable operation admission, bounded runtime
observations and campaign/participant coordination. Every worker count uses the
same journal and recovery semantics. There is no compatibility executor or
fallback to older Sysbox behavior.

## Required runtime

Run one CyberField controller and one agent-connected Sysbox API. API and agent
must use the same verified release image. Before connecting to PostgreSQL,
CyberField checks `GET /v1/capabilities` with a bounded timeout. It requires
`protocol=cyberfield-runtime-v1` and true `durable_apply`, `keyed_destroy`,
`cleanup_inspection`, `single_api_execution`, and `claim_replay`. An unavailable
or incompatible service refuses startup; it never selects a weaker protocol.

`CYBERFIELD_RECONCILE_WORKERS` controls parallelism, not an execution mode.
Supported values are 1–64. Increase only after measuring the real workload,
database lock waits and runtime backlog. Overlapping finalized Match
participant sets remain serialized at every setting.

Sysbox replays a claim only for the same agent and claim identity while its
original lease remains live. Replays do not extend expiry or increase attempt.
Conflicting claims and expired/terminal ownership remain fenced. API restarts
may require sensitive-input rehydration from CyberField; keep the master key,
scenario revisions, database and retained subnet records consistent.

## Upgrade

1. Identify the Compose project, its current image IDs, actual volumes and bind
   mounts. Record these without copying credentials into logs or Git.
2. Stop mutation admission and the single controller during the maintenance
   window. Inspect active assignments, revoked-but-unreleased access leases and
   unfinished Sysbox runs. Do not invent a new key for an unknown old operation.
3. Back up both PostgreSQL databases and the matching platform/Sysbox state,
   service identities and private deployment configuration. Restrict backup
   permissions, checksum archives, and validate database dumps with pg_restore.
4. Install one verified image for both Sysbox API and agent. Wait for API health,
   claim-replay capabilities and agent availability before starting CyberField.
5. Start the verified CyberField release with worker count 1. Apply only its
   append-only migrations; never rewrite an existing checksum or run two
   controllers during upgrade.
6. Check readiness, journal metrics and logs; exercise a dedicated smoke campaign
   through ready/provision/archive and confirm actual cleanup before reopening
   normal mutation admission. Keep the historical competition data intact.

Images built locally are release artifacts for this host, not registry releases.
Record exact image IDs and source revisions in a release manifest. For another
host, publish through an explicitly selected registry and pin its returned
manifest digest; do not fabricate a registry digest from a local image ID.

## Operational recovery

Reduce workers to 1 and restart the same compatible release to reduce pressure.
Interrupted operations retain their original key, run and fixed deadline.
There is no switch to an older execution engine. Avoid old binaries after schema
upgrade or modern side effects; database restoration alone does not undo runtime
resources or access grants. Recovery requires coordinated state reconciliation.

Inspect unresolved work on a read-only database connection:

```sql
SELECT id, assignment_id, generation, intent, intent_revision,
       status, external_ref, last_error, next_attempt_at
FROM assignment_runtime_operations
WHERE status NOT IN ('succeeded', 'handed_off')
ORDER BY created_at;
```

A failed Apply retains ownership until a newer business intent hands it to
cleanup; `handed_off` retains audit evidence and its replacement must finish.
Never delete rows, change keys, force metadata deletion or truncate migration
history to clear a blocked operation. Destroy completion, authoritative empty
inventory and ordinary metadata removal remain separate persisted steps.

See [runtime metrics](../../operations.md) for alerts and investigation. Fixed
labels describe backlog, age and diagnostic state; they do not imply a provider
latency percentile or cumulative retry counter. Single-controller/single-API
execution remains the supported deployment boundary.

## Release validation

Provide an explicit compatible `SYSBOX_IMAGE` for every real E2E invocation.
Serialize suites on a host with free test data-plane resources:

```sh
SYSBOX_IMAGE=sysbox:runtime-release make test SUITE=e2e-flow
SYSBOX_IMAGE=sysbox:runtime-release make test SUITE=e2e-resource-execution E2E_RESOURCE_WORKERS=4
SYSBOX_IMAGE=sysbox:runtime-release make test SUITE=e2e-capacity
```

Capacity samples from one cohort are evidence for that fixture, not a general
throughput guarantee. Run recovery and observability suites separately; see the
[E2E guide](../../../tests/e2e/README.md) for host isolation and image prerequisites.
