# Sysbox Apply admission and resource execution contract

R1 demonstrated that the old Apply endpoint could reuse a completed run ID and
start another execution. That baseline did not support safe recovery of a lost
admission response. The prerequisite is now implemented in Sysbox PR #43 and
consumed by CyberField's durable Apply journal. The verified image is
`sysbox:durable-apply-75a66f4`, used for both API and agent.

CyberField continues to own competition intent, operation identity and access
policy. Sysbox owns topology resource execution. The implementation does not move
resource dependencies or provider drivers into CyberField.

## Admission and recovery

1. CyberField persists topology, operation key, business intent revision,
   scenario revision, input digest and fixed deadline before submission.
   Sensitive input values are re-derived, not persisted in plaintext.
2. The same key and immutable payload return the original run after response
   loss, terminal completion or API restart. Replays do not restart a terminal
   run. Intentional retries require a new business intent and appropriate
   ownership transfer.
3. Changed revision, input digest or deadline under the same key is a conflict.
   CyberField records unresolved conflicts as `blocked`; it does not silently
   substitute a new key.
4. A restarted API reports `inputs_required` for an admitted run needing its
   in-memory inputs. CyberField supplies the same payload/key, retaining the
   external reference. This contract requires one fixed Sysbox API endpoint.
5. Failed/cancelled Apply is terminal only after provider confirmation. Its
   journal row retains ownership until a newer lifecycle intent atomically
   transfers that ownership to cleanup. Unknown transport outcomes do not
   authorize another generation or destructive operation.
6. Missing workspaces receive a durable keyed no-op Destroy receipt only after
   authoritative absence checks. Cleanup inspection, confirmed completion and
   metadata deletion remain distinct; HTTP 404 alone is not absence evidence.

Modern startup validates `GET /v1/capabilities` before database connection:
`protocol=cyberfield-runtime-v1`, with `durable_apply`, `keyed_destroy`,
`cleanup_inspection` and `single_api_execution` all true. Legacy remains the
explicit default and cannot start over unfinished modern journal entries.

## Evidence and limits

Acceptance covers immutable replay, changed-payload conflicts, restart and
same-key input resupply, strict operation identity, failed-Apply handoff and
append-only 007→008 migration. Real modern core/access tests (five) and the
cross-team concurrency/API-restart case (one) have passed with the new image.
The full 17-case modern suite also passed; exact revisions and artifacts are in
[the acceptance record](../operations/resource-execution-acceptance.md).

Both CyberField and Sysbox API remain single-instance. Do not interpret a
durable admission ledger as support for multiple active APIs or random routing
of input resupply. Agent task-claim response loss is a separate existing
limitation; API-level idempotency does not establish exactly-once agent delivery
or provider execution. Backups must preserve compatible platform and Sysbox
state, and runtime effects must be reconciled after restore.

See [rollout and rollback](../operations/resource-execution-rollout.md) for mode
configuration, journal inspection and the guarded return to legacy execution.
