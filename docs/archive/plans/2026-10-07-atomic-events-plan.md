# Atomic assignment lifecycle events

1. Add a regression proving terminal persistence gets a detached, bounded context.
2. Require an Event argument on all five lifecycle commits; remove post-commit appends. Rebuild events describe the generation claim, before runtime effects.
3. Insert the event using the same PostgreSQL transaction as assignment, subnet and cleanup changes. Reject mismatched/empty lifecycle events. CAS losers append nothing.
4. Exercise all five commits against PostgreSQL: success, stale version, and an event INSERT trigger failure that must roll back every affected table.
5. Update existing fake stores and call sites; run reconcile race tests, PostgreSQL tests, and full Go tests.

Terminal database writes detach cancellation but have a five-second timeout. Standalone diagnostic events remain separate from lifecycle commits.
