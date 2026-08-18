CREATE TABLE IF NOT EXISTS observation_sources (
    id text PRIMARY KEY,
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
    team_id text NOT NULL,
    challenge_id text NOT NULL,
    assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    sandbox_id text NOT NULL,
    generation bigint NOT NULL CHECK (generation > 0),
    node_id text NOT NULL DEFAULT '',
    source_type text NOT NULL,
    status text NOT NULL,
    correlation_id text NOT NULL,
    external_ref text NOT NULL DEFAULT '',
    failure_class text NOT NULL DEFAULT '',
    window_start timestamptz,
    window_end timestamptz,
    updated_at timestamptz NOT NULL,
    UNIQUE (assignment_id, source_type, correlation_id)
);
CREATE INDEX IF NOT EXISTS observation_sources_competition ON observation_sources(competition_id, source_type, status);
