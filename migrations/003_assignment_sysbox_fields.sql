-- 003_assignment_sysbox_fields.sql
--
-- Assignments gain the two fields the reconciler needs to apply a topology
-- correctly once a campaign is committed:
--
--   - sysbox_revision: the sysbox-side content address (the sysbox/ subtree's
--     digest, returned by POST /v1/revisions). Apply must target this, not the
--     whole-bundle ScenarioRevisionID, because sysbox only ever sees the
--     sysbox/ subtree.
--   - canary_variable: the sensitive HCL variable name the canary is injected
--     into at apply time (from canary.yaml). It is the key of apply's inputs
--     map.
--
-- Both are empty-string defaults: an assignment whose scenario declared no
-- canary keeps an empty canary_variable, and an empty sysbox_revision is the
-- pre-C1 shape (reconciled rows seeded before this migration), never a value
-- the campaign build path would produce.
--
-- Migrations only ever append (docs/architecture.md 第六节, 第八节): this
-- file is a new migration, not an edit to 001_init.sql.

ALTER TABLE assignments ADD COLUMN sysbox_revision TEXT NOT NULL DEFAULT '';
ALTER TABLE assignments ADD COLUMN canary_variable TEXT NOT NULL DEFAULT '';
