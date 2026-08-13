CREATE TABLE initializations (
    id text PRIMARY KEY,
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE CASCADE,
    generation bigint NOT NULL CHECK (generation > 0),
    revision_id text NOT NULL,
    state text NOT NULL,
    version bigint NOT NULL DEFAULT 0,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (sandbox_id, generation)
);

CREATE TABLE generated_value_instances (
    id text PRIMARY KEY,
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE CASCADE,
    generation bigint NOT NULL CHECK (generation > 0),
    definition_key text NOT NULL,
    purpose text NOT NULL,
    secret_ref text NOT NULL,
    digest text NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    state text NOT NULL CHECK (state IN ('active', 'retired')),
    created_at timestamptz NOT NULL,
    retired_at timestamptz,
    UNIQUE (sandbox_id, generation, definition_key)
);
