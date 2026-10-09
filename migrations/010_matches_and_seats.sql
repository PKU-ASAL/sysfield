-- Pairing conversion intentionally requires new test state; no silent orphan
-- assignments or backfill based on the old ownership model.
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM assignments) THEN
        RAISE EXCEPTION 'match model requires clean test state';
    END IF;
END $$;

ALTER TABLE campaigns ADD COLUMN mode text NOT NULL DEFAULT 'offensive'
    CHECK (mode IN ('offensive','adversarial'));
ALTER TABLE assignments ADD CONSTRAINT assignments_id_campaign_unique UNIQUE (id,campaign_id);

CREATE TABLE matches (
    id text PRIMARY KEY,
    campaign_id text NOT NULL REFERENCES campaigns(id),
    assignment_id text NOT NULL UNIQUE,
    finalized boolean NOT NULL DEFAULT false,
    UNIQUE (id,campaign_id),
    FOREIGN KEY (assignment_id,campaign_id) REFERENCES assignments(id,campaign_id) ON DELETE CASCADE
);
CREATE TABLE match_seats (
    id text PRIMARY KEY,
    match_id text NOT NULL,
    campaign_id text NOT NULL,
    team_id text NOT NULL,
    role text NOT NULL CHECK (role IN ('red','blue')),
    FOREIGN KEY (match_id,campaign_id) REFERENCES matches(id,campaign_id) ON DELETE CASCADE,
    FOREIGN KEY (campaign_id,team_id) REFERENCES campaign_teams(campaign_id,team_id),
    UNIQUE (match_id,role),
    UNIQUE (match_id,team_id)
);
CREATE INDEX match_seats_participation_idx ON match_seats(campaign_id,team_id);

-- Pairings are created atomically already finalized, not edited after admission.
CREATE FUNCTION reject_pairing_update() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_TABLE_NAME='matches' THEN
        IF NOT OLD.finalized AND NEW.finalized AND (to_jsonb(NEW)-'finalized')=(to_jsonb(OLD)-'finalized') THEN RETURN NEW; END IF;
    END IF;
    IF NEW IS DISTINCT FROM OLD THEN RAISE EXCEPTION 'finalized pairing is immutable'; END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER matches_immutable BEFORE UPDATE ON matches FOR EACH ROW EXECUTE FUNCTION reject_pairing_update();
CREATE TRIGGER match_seats_immutable BEFORE UPDATE ON match_seats FOR EACH ROW EXECUTE FUNCTION reject_pairing_update();

CREATE FUNCTION freeze_campaign_mode() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF NEW.mode IS DISTINCT FROM OLD.mode AND
       (OLD.state <> 'draft' OR EXISTS (SELECT 1 FROM matches WHERE campaign_id=OLD.id)) THEN
        RAISE EXCEPTION 'campaign mode is frozen';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER campaigns_mode_frozen BEFORE UPDATE OF mode ON campaigns FOR EACH ROW EXECUTE FUNCTION freeze_campaign_mode();

CREATE FUNCTION reject_finalized_seat_insert() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    PERFORM 1 FROM matches WHERE id=NEW.match_id AND NOT finalized FOR UPDATE;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'finalized pairing cannot gain seats';
    END IF;
    RETURN NEW;
END $$;
CREATE TRIGGER match_seats_insert_guard BEFORE INSERT ON match_seats FOR EACH ROW EXECUTE FUNCTION reject_finalized_seat_insert();

-- Delayed until commit so the match and both seats can be inserted together.
CREATE FUNCTION validate_match_seats() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target text; selected_mode text; is_finalized boolean; reds integer; blues integer;
BEGIN
    IF TG_TABLE_NAME='matches' THEN target:=NEW.id;
    ELSIF TG_OP='DELETE' THEN target:=OLD.match_id;
    ELSE target:=NEW.match_id; END IF;
    SELECT c.mode,m.finalized INTO selected_mode,is_finalized FROM matches m JOIN campaigns c ON c.id=m.campaign_id WHERE m.id=target FOR SHARE OF c;
    IF NOT FOUND THEN RETURN NULL; END IF;
    SELECT count(*) FILTER(WHERE role='red'),count(*) FILTER(WHERE role='blue') INTO reds,blues FROM match_seats WHERE match_id=target;
    IF NOT is_finalized OR reds<>1 OR blues>1 OR (selected_mode='adversarial' AND blues<>1) THEN
        RAISE EXCEPTION 'match requires exactly one red and mode-appropriate blue';
    END IF;
    IF TG_TABLE_NAME='match_seats' AND TG_OP='DELETE' THEN
        RAISE EXCEPTION 'finalized seat cannot be removed';
    END IF;
    RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER matches_complete AFTER INSERT OR UPDATE ON matches DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION validate_match_seats();
CREATE CONSTRAINT TRIGGER match_seats_complete AFTER INSERT OR DELETE ON match_seats DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION validate_match_seats();

CREATE FUNCTION reject_live_match_delete() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF EXISTS (SELECT 1 FROM assignments WHERE id=OLD.assignment_id) THEN
        RAISE EXCEPTION 'finalized match cannot be deleted while assignment exists';
    END IF;
    RETURN OLD;
END $$;
CREATE TRIGGER matches_delete_guard BEFORE DELETE ON matches FOR EACH ROW EXECUTE FUNCTION reject_live_match_delete();
