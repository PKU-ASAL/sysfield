-- Old campaigns keep fixed scores. Only the committed -> open transition may
-- select a policy; configuration is otherwise immutable after commit.
ALTER TABLE campaigns ADD COLUMN scoring_policy jsonb NOT NULL DEFAULT '{"mode":"fixed","minimum_percent":0,"half_life_teams":0}';
ALTER TABLE campaigns ADD CONSTRAINT campaign_scoring_policy_valid CHECK (
 (scoring_policy->>'mode'='fixed' AND (scoring_policy->>'minimum_percent')::int=0 AND (scoring_policy->>'half_life_teams')::int=0)
 OR (scoring_policy->>'mode'='locked_exponential' AND (scoring_policy->>'minimum_percent')::int BETWEEN 0 AND 100 AND (scoring_policy->>'half_life_teams')::int BETWEEN 1 AND 1000000)
);
CREATE FUNCTION guard_campaign_scoring_policy() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.scoring_policy IS DISTINCT FROM OLD.scoring_policy AND NOT (OLD.state='committed' AND NEW.state='open') THEN
  RAISE EXCEPTION 'scoring policy may only be selected when opening';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER campaign_scoring_policy_frozen BEFORE UPDATE ON campaigns FOR EACH ROW EXECUTE FUNCTION guard_campaign_scoring_policy();

CREATE TABLE scoring_objective_counters (
 campaign_id text NOT NULL REFERENCES campaigns(id),
 revision_id text NOT NULL REFERENCES scenarios(revision_id),
 objective_key text NOT NULL,
 solves integer NOT NULL DEFAULT 0 CHECK(solves>=0),
 PRIMARY KEY(campaign_id,revision_id,objective_key)
);
-- A team counts once even across restart reimports. Its first locked award is
-- reused on a fresh progress lineage; preserved lineage remains deduplicated.
CREATE TABLE scoring_objective_solves (
 campaign_id text NOT NULL,
 revision_id text NOT NULL,
 objective_key text NOT NULL,
 team_id text NOT NULL,
 solve_order integer NOT NULL CHECK(solve_order>0),
 base_score integer NOT NULL CHECK(base_score>=0),
 awarded_score integer NOT NULL CHECK(awarded_score>=0),
 policy jsonb NOT NULL,
 awarded_at timestamptz NOT NULL,
 PRIMARY KEY(campaign_id,revision_id,objective_key,team_id),
 UNIQUE(campaign_id,revision_id,objective_key,solve_order),
 FOREIGN KEY(campaign_id,revision_id,objective_key) REFERENCES scoring_objective_counters,
 FOREIGN KEY(campaign_id,team_id) REFERENCES campaign_teams(campaign_id,team_id)
);
