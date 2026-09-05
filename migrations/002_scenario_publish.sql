-- 002_scenario_publish.sql
--
-- Add the one competition-side field publishing needs beyond the immutable
-- revision identity already in 001: which sensitive HCL variable carries the
-- canary. docs/design/scenario-authoring.md 四 names this as the only thing
-- canary.yaml declares — a variable name, so apply-time knows which inputs key
-- to fill. Everything else about the canary (where it lands, what it looks
-- like) belongs to the author's HCL or to crypto/rand, never to a column here.
--
-- Migrations only ever append (docs/architecture.md 第六节, 第八节): this
-- file is a new migration, not an edit to 001_init.sql.

-- canary_variable: the HCL sensitive variable name the canary is injected
-- through at apply time. Empty string means "no canary declared", which is
-- legitimate — canary.yaml is optional per docs/design/scenario-authoring.md.
ALTER TABLE scenarios ADD COLUMN canary_variable TEXT NOT NULL DEFAULT '';
