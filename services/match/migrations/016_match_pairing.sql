-- Adversarial Matches are fixed red-blue pairings. Keep existing aggregate IDs
-- for historical environments, but allow a red team to face another blue team
-- in a separate aggregate. Offensive remains one aggregate per red team.
ALTER TABLE match_groups DROP CONSTRAINT match_groups_campaign_id_red_team_id_key;

CREATE UNIQUE INDEX match_groups_red_only_unique
    ON match_groups (campaign_id, red_team_id)
    WHERE blue_team_id IS NULL;

CREATE UNIQUE INDEX match_groups_pair_unique
    ON match_groups (campaign_id, red_team_id, blue_team_id)
    WHERE blue_team_id IS NOT NULL;

DELETE FROM match_groups g
USING campaigns c
WHERE c.id = g.campaign_id
  AND c.mode = 'adversarial'
  AND g.blue_team_id IS NULL
  AND NOT EXISTS (
      SELECT 1 FROM match_group_environments e WHERE e.match_group_id = g.id
  );
