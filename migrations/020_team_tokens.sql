-- Reusable team login credentials. The old team_join_credentials table remains
-- for migration compatibility and historical audit; new logins use this table.
CREATE TABLE team_tokens (
    id BIGSERIAL PRIMARY KEY,
    campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
    team_id TEXT NOT NULL,
    token_hash TEXT NOT NULL UNIQUE,
    issued_at TIMESTAMPTZ NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL,
    revoked_at TIMESTAMPTZ,
    FOREIGN KEY (campaign_id, team_id) REFERENCES campaign_teams(campaign_id, team_id)
);
CREATE INDEX team_tokens_lookup ON team_tokens(token_hash, expires_at);

INSERT INTO team_tokens (campaign_id, team_id, token_hash, issued_at, expires_at)
SELECT campaign_id, team_id, token_hash, issued_at, expires_at
FROM team_join_credentials
WHERE consumed_at IS NULL AND revoked_at IS NULL
ON CONFLICT (token_hash) DO NOTHING;
