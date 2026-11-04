-- Resource identifiers are embedded in topology and Docker/Sysbox names.
-- Refuse to silently rewrite legacy rows: operators must archive/remove them
-- before this constraint migration can complete.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM campaigns WHERE id !~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$') THEN
        RAISE EXCEPTION 'invalid campaign identifier exists; archive or remove it before migration';
    END IF;
    IF EXISTS (SELECT 1 FROM campaign_teams WHERE team_id !~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$') THEN
        RAISE EXCEPTION 'invalid team identifier exists; archive or remove it before migration';
    END IF;
END $$;

ALTER TABLE campaigns
    ADD CONSTRAINT campaigns_id_check CHECK (id ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$'),
    ADD CONSTRAINT campaigns_window_check CHECK (window_close_at > window_open_at),
    ADD CONSTRAINT campaigns_disclosure_check CHECK (disclosure IN ('low', 'mid', 'high'));

ALTER TABLE campaign_teams
    ADD CONSTRAINT campaign_teams_team_id_check CHECK (team_id ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$');
