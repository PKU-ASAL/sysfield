-- This release starts from empty competition state. Published migrations stay
-- pinned, but the final schema has one Match per red team or fixed pairing.
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM campaigns) THEN
        RAISE EXCEPTION 'aggregate Match schema requires an empty competition database';
    END IF;
END $$;

DROP TABLE match_seats CASCADE;
DROP TABLE matches CASCADE;
DROP FUNCTION validate_match_seats();
DROP FUNCTION reject_finalized_seat_insert();
DROP FUNCTION reject_live_match_delete();
DROP FUNCTION reject_pairing_update();

ALTER TABLE match_groups RENAME TO matches;
ALTER TABLE match_group_environments RENAME TO match_environments;
ALTER TABLE match_environments RENAME COLUMN match_group_id TO match_id;

CREATE TABLE match_seats (
    id text PRIMARY KEY,
    match_id text NOT NULL,
    campaign_id text NOT NULL,
    team_id text NOT NULL,
    role text NOT NULL CHECK (role IN ('red','blue')),
    FOREIGN KEY (match_id,campaign_id) REFERENCES matches(id,campaign_id) ON DELETE CASCADE,
    FOREIGN KEY (campaign_id,team_id) REFERENCES campaign_teams(campaign_id,team_id),
    UNIQUE (match_id,role),
    UNIQUE (match_id,team_id),
    UNIQUE (id,match_id,campaign_id,team_id,role)
);

CREATE TABLE match_observers (
    match_id text PRIMARY KEY,
    campaign_id text NOT NULL,
    team_id text NOT NULL,
    FOREIGN KEY (match_id,campaign_id) REFERENCES matches(id,campaign_id) ON DELETE CASCADE,
    FOREIGN KEY (campaign_id,team_id) REFERENCES campaign_teams(campaign_id,team_id)
);

ALTER TABLE match_environments
    ADD CONSTRAINT match_environments_award_target UNIQUE (match_id,assignment_id,campaign_id),
    ADD CONSTRAINT match_environments_scenario_unique UNIQUE (match_id,scenario_revision_id);
ALTER TABLE score_awards
    ADD CONSTRAINT score_awards_target_match FOREIGN KEY (match_id,assignment_id,campaign_id)
        REFERENCES match_environments(match_id,assignment_id,campaign_id),
    ADD CONSTRAINT score_awards_red_recipient FOREIGN KEY (red_seat_id,match_id,campaign_id,team_id,seat_role)
        REFERENCES match_seats(id,match_id,campaign_id,team_id,role);
ALTER TABLE reset_requests
    ADD CONSTRAINT reset_requests_requester_seat_fkey FOREIGN KEY (requester_seat)
        REFERENCES match_seats(id);

-- Assignment-scoped reads use one projection of aggregate membership.
CREATE VIEW assignment_match_scope AS
SELECT m.id, m.campaign_id, e.assignment_id
FROM matches m
JOIN match_environments e ON e.match_id=m.id;

CREATE FUNCTION guard_aggregate_match() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'Match identity is immutable';
END $$;
CREATE TRIGGER matches_immutable BEFORE UPDATE OR DELETE ON matches
    FOR EACH ROW EXECUTE FUNCTION guard_aggregate_match();

CREATE FUNCTION guard_aggregate_seat() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE owner matches%ROWTYPE;
BEGIN
    IF TG_OP <> 'INSERT' THEN
        RAISE EXCEPTION 'Match seats are immutable';
    END IF;
    SELECT * INTO owner FROM matches WHERE id=NEW.match_id FOR UPDATE;
    IF NOT FOUND OR EXISTS (SELECT 1 FROM match_environments WHERE match_id=NEW.match_id) THEN
        RAISE EXCEPTION 'finalized Match cannot gain seats';
    END IF;
    IF (NEW.role='red' AND NEW.team_id<>owner.red_team_id)
       OR (NEW.role='blue' AND NEW.team_id IS DISTINCT FROM owner.blue_team_id) THEN
        RAISE EXCEPTION 'Match seat does not match fixed pairing';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER match_seats_immutable BEFORE INSERT OR UPDATE OR DELETE ON match_seats
    FOR EACH ROW EXECUTE FUNCTION guard_aggregate_seat();

CREATE FUNCTION validate_aggregate_match() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target text; selected_mode text; fixed_blue text; red_count int; blue_count int;
BEGIN
    IF TG_TABLE_NAME='matches' THEN
        target := NEW.id;
    ELSE
        target := NEW.match_id;
    END IF;
    SELECT c.mode,m.blue_team_id INTO selected_mode,fixed_blue
    FROM matches m JOIN campaigns c ON c.id=m.campaign_id WHERE m.id=target;
    IF NOT FOUND THEN RETURN NULL; END IF;
    SELECT count(*) FILTER (WHERE role='red'),count(*) FILTER (WHERE role='blue')
      INTO red_count,blue_count FROM match_seats WHERE match_id=target;
    IF red_count<>1 OR NOT EXISTS (SELECT 1 FROM match_environments WHERE match_id=target)
       OR (selected_mode='offensive' AND (fixed_blue IS NOT NULL OR blue_count<>0))
       OR (selected_mode='adversarial' AND (fixed_blue IS NULL OR blue_count<>1)) THEN
        RAISE EXCEPTION 'Match requires mode-appropriate fixed seats';
    END IF;
    RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER matches_complete AFTER INSERT ON matches
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION validate_aggregate_match();
CREATE CONSTRAINT TRIGGER match_seats_complete AFTER INSERT ON match_seats
    DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION validate_aggregate_match();

CREATE FUNCTION guard_match_observer() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE mode text; red_team text;
BEGIN
    SELECT c.mode,m.red_team_id INTO mode,red_team
    FROM matches m JOIN campaigns c ON c.id=m.campaign_id WHERE m.id=NEW.match_id;
    IF mode<>'offensive' OR NEW.team_id=red_team THEN
        RAISE EXCEPTION 'observer requires an offensive Match and another team';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER match_observers_guard BEFORE INSERT OR UPDATE ON match_observers
    FOR EACH ROW EXECUTE FUNCTION guard_match_observer();

CREATE FUNCTION guard_match_environment() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE assignment_campaign text; assignment_revision text;
BEGIN
    IF TG_OP='UPDATE' THEN
        RAISE EXCEPTION 'Match environment membership is immutable';
    END IF;
    IF TG_OP='DELETE' THEN
        IF EXISTS (SELECT 1 FROM assignments WHERE id=OLD.assignment_id) THEN
            RAISE EXCEPTION 'Match environment cannot be removed while Assignment exists';
        END IF;
        RETURN OLD;
    END IF;
    SELECT campaign_id,revision_id INTO assignment_campaign,assignment_revision
    FROM assignments WHERE id=NEW.assignment_id;
    IF NOT FOUND OR assignment_campaign<>NEW.campaign_id
       OR assignment_revision<>NEW.scenario_revision_id THEN
        RAISE EXCEPTION 'Match environment must reference its exact Assignment';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER match_environments_guard BEFORE INSERT OR UPDATE OR DELETE ON match_environments
    FOR EACH ROW EXECUTE FUNCTION guard_match_environment();
