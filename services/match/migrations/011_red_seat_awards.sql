-- No historical score backfill or nullable recipient fallback.
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM score_awards) THEN
        RAISE EXCEPTION 'red-seat scoring requires clean test score state';
    END IF;
END $$;
ALTER TABLE matches ADD CONSTRAINT matches_target_unique UNIQUE(id,assignment_id,campaign_id);
ALTER TABLE match_seats ADD CONSTRAINT match_seats_recipient_unique UNIQUE(id,match_id,campaign_id,team_id,role);
ALTER TABLE score_awards
 ADD COLUMN match_id text NOT NULL,
 ADD COLUMN red_seat_id text NOT NULL,
 ADD COLUMN seat_role text NOT NULL DEFAULT 'red' CHECK (seat_role='red'),
 ADD CONSTRAINT score_awards_target_match FOREIGN KEY(match_id,assignment_id,campaign_id)
 REFERENCES matches(id,assignment_id,campaign_id),
 ADD CONSTRAINT score_awards_red_recipient FOREIGN KEY(red_seat_id,match_id,campaign_id,team_id,seat_role)
 REFERENCES match_seats(id,match_id,campaign_id,team_id,role);
-- Existing (assignment_id,scoring_key) uniqueness is stronger than required:
-- one finalized immutable red seat per assignment, independent of generation.
