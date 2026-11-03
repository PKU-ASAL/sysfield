-- Keep historical memberships and awards while changing playable participation.
ALTER TABLE campaign_scenarios ADD COLUMN retired_at timestamptz;
ALTER TABLE assignments
 ADD COLUMN retired_at timestamptz,
 ADD COLUMN history_visible boolean NOT NULL DEFAULT true,
 ADD COLUMN score_included boolean NOT NULL DEFAULT true,
 ADD COLUMN runtime_identity text NOT NULL DEFAULT '',
 ADD COLUMN progress_root text;
UPDATE assignments SET progress_root=id;
ALTER TABLE assignments ALTER COLUMN progress_root SET NOT NULL;
-- Older creation paths omit the lineage; initialize it to the new identity.
CREATE FUNCTION initialize_assignment_lineage() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF NEW.progress_root IS NULL THEN NEW.progress_root := NEW.id; END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER assignment_lineage BEFORE INSERT ON assignments
 FOR EACH ROW EXECUTE FUNCTION initialize_assignment_lineage();
ALTER TABLE assignments ADD CONSTRAINT assignment_progress_root_fk
 FOREIGN KEY(progress_root) REFERENCES assignments(id) DEFERRABLE INITIALLY DEFERRED;
ALTER TABLE match_environments DROP CONSTRAINT match_environments_scenario_unique;
-- Membership identity stays immutable. Current selection is recorded separately.
CREATE TABLE match_current_environments (
 match_id text NOT NULL,
 scenario_revision_id text NOT NULL,
 assignment_id text NOT NULL UNIQUE,
 PRIMARY KEY(match_id,scenario_revision_id),
 FOREIGN KEY(match_id,assignment_id) REFERENCES match_environments(match_id,assignment_id)
);
INSERT INTO match_current_environments SELECT match_id,scenario_revision_id,assignment_id FROM match_environments;
CREATE FUNCTION initialize_current_environment() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 INSERT INTO match_current_environments VALUES(NEW.match_id,NEW.scenario_revision_id,NEW.assignment_id);
 RETURN NEW;
END $$;
CREATE TRIGGER current_environment AFTER INSERT ON match_environments
 FOR EACH ROW EXECUTE FUNCTION initialize_current_environment();
CREATE TABLE campaign_scenario_operations (
 campaign_id text NOT NULL REFERENCES campaigns(id),
 idempotency_key text NOT NULL,
 request_digest text NOT NULL,
 request jsonb NOT NULL,
 kind text NOT NULL CHECK(kind IN ('import','retire')),
 result jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(campaign_id,idempotency_key)
);
CREATE VIEW included_score_awards AS
 SELECT s.* FROM score_awards s JOIN assignments a ON a.id=s.assignment_id WHERE a.score_included;
CREATE INDEX assignments_progress_root_idx ON assignments(progress_root);
ALTER TABLE score_awards ADD COLUMN progress_root text, ADD COLUMN objective_key text;
UPDATE score_awards SET progress_root=assignment_id,objective_key=substring(scoring_key from length(assignment_id)+2);
ALTER TABLE score_awards ALTER COLUMN progress_root SET NOT NULL, ALTER COLUMN objective_key SET NOT NULL;
CREATE FUNCTION initialize_award_lineage() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 SELECT progress_root INTO NEW.progress_root FROM assignments WHERE id=NEW.assignment_id;
 NEW.objective_key := substring(NEW.scoring_key from length(NEW.assignment_id)+2);
 RETURN NEW;
END $$;
CREATE TRIGGER award_lineage BEFORE INSERT ON score_awards FOR EACH ROW EXECUTE FUNCTION initialize_award_lineage();
CREATE UNIQUE INDEX score_awards_progress_objective ON score_awards(progress_root,objective_key);
