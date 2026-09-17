CREATE TABLE api_credentials (
 id TEXT PRIMARY KEY,
 name TEXT NOT NULL,
 token_hash TEXT NOT NULL UNIQUE,
 subject_kind TEXT NOT NULL CHECK(subject_kind IN ('user','team','service')),
 subject_id TEXT NOT NULL,
 issuer_kind TEXT NOT NULL,
 issuer_id TEXT NOT NULL,
 scopes TEXT[] NOT NULL CHECK(cardinality(scopes)>0),
 campaign_id TEXT NOT NULL DEFAULT '',
 team_id TEXT NOT NULL DEFAULT '',
 assignment_id TEXT NOT NULL DEFAULT '',
 generation INTEGER NOT NULL DEFAULT 0,
 created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 expires_at TIMESTAMPTZ NOT NULL,
 revoked_at TIMESTAMPTZ,
 CHECK(expires_at>created_at)
);
CREATE INDEX api_credentials_subject ON api_credentials(subject_kind,subject_id);
CREATE TABLE security_events (
 id BIGSERIAL PRIMARY KEY,
 occurred_at TIMESTAMPTZ NOT NULL DEFAULT now(),
 subject_kind TEXT NOT NULL,
 subject_id TEXT NOT NULL,
 credential_id TEXT NOT NULL,
 action TEXT NOT NULL
);
