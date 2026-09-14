-- OIDC subject binding, one-use login transactions, and revocable browser sessions.
CREATE TABLE oauth_identities (
    issuer TEXT NOT NULL,
    subject TEXT NOT NULL,
    student_id TEXT NOT NULL REFERENCES users(student_id),
    PRIMARY KEY (issuer, subject),
    UNIQUE (issuer, student_id)
);
CREATE TABLE oauth_login_flows (
    state_hash TEXT PRIMARY KEY,
    browser_hash TEXT NOT NULL,
    verifier TEXT NOT NULL,
    nonce TEXT NOT NULL,
    return_to TEXT NOT NULL,
    expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX oauth_login_flows_expiry_idx ON oauth_login_flows(expires_at);
CREATE TABLE oauth_sessions (
    token_hash TEXT PRIMARY KEY,
    student_id TEXT NOT NULL REFERENCES users(student_id),
    campaign_id TEXT NOT NULL DEFAULT '',
    team_id TEXT NOT NULL DEFAULT '',
    expires_at TIMESTAMPTZ NOT NULL,
    join_attempts INTEGER NOT NULL DEFAULT 0,
    join_window TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX oauth_sessions_expiry_idx ON oauth_sessions(expires_at);
