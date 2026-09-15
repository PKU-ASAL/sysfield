-- 016_team_enrollment.sql
CREATE TABLE team_join_credentials (
    id BIGSERIAL PRIMARY KEY,
    campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
    team_id TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    issued_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    consumed_at TIMESTAMPTZ,
    revoked_at TIMESTAMPTZ,
    FOREIGN KEY (campaign_id, team_id) REFERENCES campaign_teams(campaign_id, team_id)
);
CREATE INDEX team_join_credentials_lookup ON team_join_credentials(token_hash, expires_at);
CREATE TABLE team_sessions (
    token_hash TEXT PRIMARY KEY,
    campaign_id TEXT NOT NULL,
    team_id TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    FOREIGN KEY (campaign_id, team_id) REFERENCES campaign_teams(campaign_id, team_id) ON DELETE CASCADE
);
CREATE INDEX team_sessions_expiry ON team_sessions(expires_at);
