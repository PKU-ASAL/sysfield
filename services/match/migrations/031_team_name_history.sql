ALTER TABLE team_identity_events ADD COLUMN metadata jsonb NOT NULL DEFAULT '{}'::jsonb;
