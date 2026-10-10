# Assignment activation implementation plan

Approved scope: restore suspended ready environments in the same generation and subnet; persist access revocation with the switch; move activation orchestration into an application use case.

1. Add PostgreSQL regression tests for ready reactivation, atomic lease/package invalidation, failed preservation, window/ownership checks, concurrency and rollback. Run against an isolated real database.
2. Introduce explicit activation ports and application service. Test principal authorization, deadline, shared coordination and post-commit revocation failures before implementing. Replace HTTP orchestration with service invocation and wire it in the composition root.
3. Move activation writes out of reader.go. Lock campaign then team then assignments; update activation, teardown intent, revoked leases and packages in one transaction. Preserve generation/subnet and retain failed outcomes.
4. Persist `suspend_pending` through a new migration. Reactivation does not clear unfinished teardown. Reconcile completes pending Destroy/Delete before any new Apply, then CAS-clears the marker. Coordinate the complete round (including its snapshot load) with activation using the existing single-controller operations lock. Test blocked and failed teardown and restart recovery.
5. Run focused tests, full Go tests/vet and architecture checks. Record actual results, review changes, commit this branch for the root agent to integrate and create its PR.

A durable teardown marker is needed in addition to coordination: Sysbox destroy runs may outlive a cancelled HTTP poll or controller process. Production Sysbox Destroy already waits for its accepted run; a retry must finish teardown before re-Apply. No production deployment or cleanup is part of this work.

## Implementation and validation

Implemented the explicit `activate.Service` and repository transaction, HTTP error mapping (403 ownership, 404 missing assignment, 409 unavailable lifecycle), and production composition. `005_assignment_suspend.sql` persists teardown intent and backfills revocation for inactive legacy assignments without releasing their reserved peer addresses.

Regression evidence: both initial PostgreSQL tests failed on retained ready outcome and missing revoked_at; both pass after the transaction fix. The migration backfill test failed before adding lease/package repair and passes afterward. Tests also cover same generation/subnet, deadline cap/idempotence, retained failed outcome, unavailable windows, concurrent switches, stale completion CAS, rollback of activation and revocation, restart with pending teardown, delayed destroy, delete failure and shared coordination.

Validation completed: full Go suite and `go vet ./...`; full isolated PostgreSQL suite (9.117 seconds); final activation PostgreSQL regressions; Python E2E harness flow unit tests (11 passed). A full isolated-stack regression is added as `tests/e2e/test_flow.py::test_ready_assignment_restores_after_full_and_rapid_switches`; the integration owner runs it after merging the independent branches. Do not count its presence as a real Sysbox/WireGuard pass.

Operational limit: single-controller coordination covers a full reconciliation round. A slow Sysbox destroy (up to its existing five-minute polling timeout) can delay activation and provisioning. This deliberately preserves the approved serialization model; finer per-assignment coordination and multi-controller leases are separate work.

After integration with the merged atomic-events PR: full PostgreSQL suite passed on a fresh isolated database (11.028 seconds), activation/reconcile race tests passed, and full Go tests plus vet passed. Existing local-admin/OAuth fixtures are not rerunnable against a previously used database; create a fresh disposable database for each full run. Reusing the earlier database exposed those fixture collisions, and a fresh run verified the merged code without altering production behavior to accommodate test data.
