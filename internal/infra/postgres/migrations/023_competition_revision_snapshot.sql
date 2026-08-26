ALTER TABLE competition_challenges
    ADD COLUMN revision_id text;

UPDATE competition_challenges AS membership
SET revision_id = challenge.revision_id
FROM challenges AS challenge
WHERE challenge.id = membership.challenge_id;

ALTER TABLE competition_challenges
    ALTER COLUMN revision_id SET NOT NULL,
    ADD CONSTRAINT competition_challenges_revision_fk
        FOREIGN KEY (revision_id) REFERENCES scenario_revisions(id) ON DELETE RESTRICT;

CREATE FUNCTION reject_competition_revision_snapshot_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.revision_id IS DISTINCT FROM OLD.revision_id THEN
        RAISE EXCEPTION 'competition challenge revision snapshot is immutable';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER competition_challenges_revision_snapshot_immutable
BEFORE UPDATE OF revision_id ON competition_challenges
FOR EACH ROW EXECUTE FUNCTION reject_competition_revision_snapshot_update();
