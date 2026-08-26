ALTER TABLE challenges
    ADD COLUMN IF NOT EXISTS preparation_lane text NOT NULL DEFAULT 'parallel'
        CHECK (preparation_lane IN ('parallel', 'serialized'));

ALTER TABLE competition_challenges
    ADD COLUMN IF NOT EXISTS preparation_lane text;

UPDATE competition_challenges AS membership
SET preparation_lane = challenge.preparation_lane
FROM challenges AS challenge
WHERE challenge.id = membership.challenge_id
  AND membership.preparation_lane IS NULL;

ALTER TABLE competition_challenges
    ALTER COLUMN preparation_lane SET DEFAULT 'parallel',
    ALTER COLUMN preparation_lane SET NOT NULL;

ALTER TABLE competition_challenges
    ADD CONSTRAINT competition_challenges_preparation_lane_check
    CHECK (preparation_lane IN ('parallel', 'serialized'));

CREATE OR REPLACE FUNCTION reject_competition_preparation_lane_snapshot_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.preparation_lane IS DISTINCT FROM OLD.preparation_lane THEN
        RAISE EXCEPTION 'competition challenge preparation lane snapshot is immutable';
    END IF;
    RETURN NEW;
END;
$$;

DROP TRIGGER IF EXISTS competition_challenges_preparation_lane_snapshot_immutable ON competition_challenges;
CREATE TRIGGER competition_challenges_preparation_lane_snapshot_immutable
BEFORE UPDATE OF preparation_lane ON competition_challenges
FOR EACH ROW EXECUTE FUNCTION reject_competition_preparation_lane_snapshot_update();
