# Resource execution rollout and rollback

Status: acceptance in progress; modern execution is **not approved for rollout**.

The refactor introduces migrations 006 (business/suspension intent revisions)
and 007 (durable runtime operations). Migrations 001–005 are unchanged. Deploy
one controller at a time. The legacy path remains the default. Worker count alone
does not authorize enabling modern execution.

## Protocol gate

R1 demonstrated that Apply reuses an ID after terminal completion and does not
provide the durable immutable attempt identity needed for safe unknown-response
recovery. Destroy key replay is independently verified and cannot establish an
Apply guarantee. `CYBERFIELD_RESOURCE_EXECUTION=enabled` must fail startup until
that prerequisite is met. No override or invented capability flag can turn an
unverified service into a safe executor.

Before enabling it, first resolve the local absent-topology handoff as well: after a completed suspension has deleted metadata, archive must consume that durable cleanup evidence rather than submit a fresh destroy against missing metadata. Until this is specified and tested, experimental archive may safely remain blocked. Never treat a standalone 404 as completion.

Also require a pinned Sysbox build and real protocol tests for:
immutable Apply attempt identity, response-loss replay, process restart, stale
operation isolation, metadata cleanup, and recovery across coordinated backups.
The modern scheduler is exercised with deterministic adapters only in this batch.

## Upgrade rehearsal

`TestResourceExecutionUpgradeFrom005PreservesPendingIntent` creates an isolated
random database, applies 001–005, seeds pending suspension, upgrades, and confirms
intent backfill and operation receipt/key persistence after repository restart.
It removes only its own database. Set CYBERFIELD_TEST_DATABASE_URL to a disposable
test service with CREATE DATABASE permission; never use production credentials.

## Rollback procedure

1. Stop mutation admission and gracefully stop the single controller. Do not run
   two versions against the same database/runtime at once.
2. Inspect operations using an authorized read-only connection:

   ```sql
   SELECT id, assignment_id, generation, intent_revision, status, last_error
   FROM assignment_runtime_operations
   WHERE status <> 'succeeded'
   ORDER BY created_at;
   ```

3. If any rows remain, **do not start an old binary that ignores these rows**.
   Reconcile the original external receipt/key with the current compatible
   controller; never create replacement keys merely to drain the table.
4. Even after draining, 005-era binaries reject newer migration checksums. Do not
   delete schema_migrations rows or drop new tables to force startup. Use the
   current compatible binary in legacy mode, or a separately tested compatibility
   release that understands 006/007. Restoring an old database snapshot cannot
   undo external side effects and is not a general rollback.
5. Verify ready/package/revocation behavior and current runtime inventory before
   restoring mutation admission.

Failed/blocked operations are unresolved. An inventory 404, accepted request or
metadata absence is not a substitute for execution completion evidence. Persisted
`deleting` is a distinct stage so retry after deletion does not infer completion
from a later inventory 404.

## Validation evidence

Final executed commands, pass/skip results and remaining blockers are recorded in
`resource-execution-acceptance.md`. A passed legacy E2E does not authorize the new
mode; startup gating is a deliberate release requirement.
