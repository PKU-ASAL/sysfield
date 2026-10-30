-- Historical campaign memberships retain their revision identity independently
-- of the global catalog. Current roster admission locks and verifies scenarios
-- in its transaction; global deletion rejects all current roster references.
ALTER TABLE campaign_scenarios DROP CONSTRAINT campaign_scenarios_revision_id_fkey;
