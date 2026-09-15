-- 014_scoring.sql
-- Internal score ledger. Awards are immutable snapshots: later solves may
-- change the current value for unsolved flags, but never rewrite an award.
CREATE TABLE scoring_events (
    id BIGSERIAL PRIMARY KEY,
    campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
    assignment_id TEXT NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    scoring_key TEXT NOT NULL,
    kind TEXT NOT NULL,
    base_score INTEGER NOT NULL CHECK (base_score >= 0),
    occurred_at TIMESTAMPTZ NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb
);
CREATE INDEX scoring_events_key_idx ON scoring_events (campaign_id, scoring_key, occurred_at, id);

CREATE TABLE score_awards (
    event_id BIGINT PRIMARY KEY REFERENCES scoring_events(id) ON DELETE CASCADE,
    campaign_id TEXT NOT NULL REFERENCES campaigns(id) ON DELETE CASCADE,
    assignment_id TEXT NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    team_id TEXT NOT NULL,
    scoring_key TEXT NOT NULL,
    kind TEXT NOT NULL,
    awarded_score INTEGER NOT NULL CHECK (awarded_score >= 0),
    awarded_at TIMESTAMPTZ NOT NULL,
    metadata JSONB NOT NULL DEFAULT '{}'::jsonb,
    UNIQUE (assignment_id, scoring_key)
);
CREATE INDEX score_awards_campaign_idx ON score_awards (campaign_id, awarded_at);
CREATE INDEX score_awards_team_idx ON score_awards (campaign_id, team_id, awarded_at);
