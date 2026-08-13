CREATE TABLE IF NOT EXISTS schema_migrations (
    version bigint PRIMARY KEY,
    applied_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE scenario_revisions (
    id text PRIMARY KEY,
    scenario_id text NOT NULL,
    provider text NOT NULL,
    source text NOT NULL,
    digest text NOT NULL,
    content bytea NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (scenario_id, digest)
);

CREATE TABLE sandboxes (
    id text PRIMARY KEY,
    revision_id text NOT NULL REFERENCES scenario_revisions(id),
    provider text NOT NULL,
    generation bigint NOT NULL CHECK (generation > 0),
    state text NOT NULL,
    provider_handle jsonb,
    provider_operation jsonb,
    quarantine_reason text NOT NULL DEFAULT '',
    version bigint NOT NULL CHECK (version >= 0),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL
);

CREATE TABLE provider_operations (
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE CASCADE,
    external_id text NOT NULL,
    status text NOT NULL,
    payload jsonb NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (sandbox_id, external_id),
    UNIQUE (external_id)
);

CREATE UNIQUE INDEX sandboxes_one_nonterminal_operation
    ON provider_operations (sandbox_id)
    WHERE status IN ('pending', 'running');

CREATE TABLE domain_events (
    id text PRIMARY KEY,
    event_type text NOT NULL,
    aggregate_id text NOT NULL,
    aggregate_type text NOT NULL,
    occurred_at timestamptz NOT NULL,
    payload jsonb NOT NULL
);

CREATE INDEX domain_events_aggregate
    ON domain_events (aggregate_type, aggregate_id, occurred_at);
