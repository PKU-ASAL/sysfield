-- Release rules belong to retained campaign membership, not the removable catalog.
ALTER TABLE campaign_scenarios ADD COLUMN release_mode text NOT NULL DEFAULT 'auto'
 CHECK (release_mode IN ('auto','force_open','force_closed'));
CREATE TABLE campaign_scenario_dependencies (
 campaign_id text NOT NULL,
 revision_id text NOT NULL,
 prerequisite_revision_id text NOT NULL,
 PRIMARY KEY (campaign_id,revision_id,prerequisite_revision_id),
 CHECK (revision_id <> prerequisite_revision_id),
 FOREIGN KEY (campaign_id,revision_id) REFERENCES campaign_scenarios(campaign_id,revision_id),
 FOREIGN KEY (campaign_id,prerequisite_revision_id) REFERENCES campaign_scenarios(campaign_id,revision_id)
);
CREATE INDEX campaign_scenario_dependents ON campaign_scenario_dependencies(campaign_id,prerequisite_revision_id);
ALTER TABLE campaign_scenario_operations DROP CONSTRAINT campaign_scenario_operations_kind_check;
ALTER TABLE campaign_scenario_operations ADD CHECK (kind IN ('import','retire','release_rules','release_mode'));
ALTER TABLE campaign_scenario_operations ADD COLUMN actor text, ADD COLUMN reason text;

-- Pause is not removal. Repair only uniquely identifiable nonretired memberships;
-- ambiguous historical data must be inspected rather than guessed.
DO $$ BEGIN
 IF EXISTS (SELECT 1 FROM match_environments e JOIN assignments a ON a.id=e.assignment_id
  WHERE a.retired_at IS NULL GROUP BY e.match_id,e.scenario_revision_id HAVING count(*)>1) THEN
  RAISE EXCEPTION 'ambiguous current environments; repair membership before release migration';
 END IF;
END $$;
INSERT INTO match_current_environments(match_id,scenario_revision_id,assignment_id)
 SELECT e.match_id,e.scenario_revision_id,e.assignment_id FROM match_environments e
 JOIN assignments a ON a.id=e.assignment_id
 WHERE a.retired_at IS NULL
 ON CONFLICT(match_id,scenario_revision_id) DO NOTHING;
