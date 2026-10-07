# Resource execution rollout and rollback

Modern execution is implemented and guarded by a runtime capability handshake.
The default remains `CYBERFIELD_RESOURCE_EXECUTION=legacy` with one worker.
Acceptance has passed 16 legacy tests and the full 17-test modern suite, including
cross-team progress and API restart. Exact revisions and artifacts are in
[the acceptance record](resource-execution-acceptance.md).

## Supported configuration

| Setting | Contract |
| --- | --- |
| `CYBERFIELD_RESOURCE_EXECUTION=legacy` | Default; `CYBERFIELD_RECONCILE_WORKERS=1`; no capability probe |
| `CYBERFIELD_RESOURCE_EXECUTION=enabled` | Explicit modern mode; 1–64 workers; capability preflight required |
| `SYSBOX_IMAGE=sysbox:durable-apply-75a66f4` | Verified dependency from Sysbox PR #43; use for both API and agent |

The image tag above was built locally for acceptance; it is not a published
registry artifact. Build from Sysbox PR #43 commit `75a66f4` using its Dockerfile,
then distribute and pin the resulting image through your normal registry:

```sh
docker build --build-arg VERSION=durable-apply-pr --build-arg REVISION=75a66f4 \
  -t sysbox:durable-apply-75a66f4 .
```

Before connecting to PostgreSQL or running migrations, modern startup requests
`GET /v1/capabilities` with a five-second timeout. It requires protocol
`cyberfield-runtime-v1` and `durable_apply`, `keyed_destroy`,
`cleanup_inspection`, `single_api_execution` all true. Missing fields, an old
endpoint returning 404, malformed responses or unavailable service refuse
startup. Capability advertisement is compatibility evidence, not a replacement
for testing the actual image and persistence backend.

Run one CyberField controller and one Sysbox API. `single_api_execution` states
a restriction: do not load-balance across API replicas. A restarted API requests
sensitive inputs through `inputs_required`; CyberField re-derives and supplies
them to the same key/run at the same endpoint. Plaintext inputs are not in the
operation journal. Preserve the master key and retained subnet records needed
for reconstruction.

Agent claim response loss remains a separate existing delivery limitation.
Keyed API admission and rehydration do not establish exactly-once agent
execution or automatic recovery of every agent delivery failure.

## Upgrade

1. Back up the identified instance and stop its single controller before
   replacing executors. Do not run old and new controllers concurrently.
2. Upgrade the Sysbox API and agent to the same verified image. Confirm the
   capability response and protocol tests against that deployment.
3. Apply the append-only migrations: 006 adds business/suspension intent
   revisions; 007 adds the durable destroy journal; 008 extends it for Apply.
   Existing 001–007 checksums remain unchanged. Tests cover upgrade from 005
   and a populated 007 journal through 008, including preserved receipts.
4. Set execution mode and worker count explicitly. Start conservatively and
   inspect round logs (`considered`, `failed`, `timed_out`, `elapsed`) and journal
   state while exercising activation, provision, reset and archive.
5. Check both business completion and actual runtime/access cleanup before
   admitting normal traffic. Do not treat an accepted request as completion.

Apply's first deadline is the earlier of `now + CYBERFIELD_APPLY_TTL` and the
assignment readiness deadline. Retries and restarts keep that persisted deadline.
A transport failure retains the original key. A verified failed Apply can be
atomically handed to cleanup for a newer business intent; a conflict is retained
as `blocked`, not retried under a replacement key.

## Rollback

Stop new mutation admission before draining. On an authorized read-only
connection, inspect:

```sql
SELECT id, assignment_id, generation, intent, intent_revision,
       status, external_ref, last_error, next_attempt_at
FROM assignment_runtime_operations
WHERE status NOT IN ('succeeded', 'handed_off')
ORDER BY created_at;
```

If any rows remain, keep a compatible modern controller for recovery. Same-version
legacy startup explicitly refuses those rows, including failed or blocked work.
`handed_off` retains the old operation's audit history; its replacement cleanup
must also finish. Never change keys or delete journal records to force draining.

After draining, stop the controller, select legacy with one worker and restart
using a binary that understands 006/007/008. A 005-era binary rejects newer
migration checksums. Do not remove migration rows or drop new tables to force an
old binary to start. A database snapshot cannot undo external resource effects;
restore requires the coordinated platform/Sysbox backup procedure.

## Cleanup and diagnosis

Destroy completion, authoritative empty resource inspection and metadata deletion
are separate durable steps. Missing and already-deleted workspaces use Sysbox's
persisted keyed no-op Destroy receipt plus authoritative inspection. A standalone
404 never proves that resources were released. Persisted `deleting` allows retry
of metadata removal without interpreting a later 404 as runtime completion.

Modern reset returns conflict while suspension or unresolved runtime work remains,
including earlier generations. Confirm the original operation's state before
retrying; do not bypass this guard. Unknown admission, payload conflicts and
failed cleanup retain ownership and require compatible recovery or investigation.

Run the dedicated isolated concurrency/restart suite with explicit test settings:

```sh
SYSBOX_IMAGE=sysbox:durable-apply-75a66f4 \
make test SUITE=e2e-resource-execution E2E_RESOURCE_WORKERS=4
```

It verifies that another team can reset and provision while a real slow check is
held, pauses only its own controller to observe API input rehydration, verifies
unchanged operation/run identity, then archives and checks every generation.
Serialize it with other real E2E suites on an idle dedicated host.
