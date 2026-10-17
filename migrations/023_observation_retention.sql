CREATE TABLE observation_segment_catalog (
    topology text NOT NULL,
    sequence bigint NOT NULL CHECK (sequence > 0),
    source_file text NOT NULL,
    logical_bytes bigint NOT NULL CHECK (logical_bytes >= 0),
    event_count bigint NOT NULL CHECK (event_count >= 0),
    sha256 text NOT NULL CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    publication_state text NOT NULL CHECK (publication_state IN ('active','sealed','compressed','uploaded_verified','reclaimable','reclaimed','gap')),
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (topology, sequence)
);
CREATE TABLE observation_maintenance_tasks (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    topology text NOT NULL,
    sequence bigint NOT NULL CHECK (sequence > 0),
    operation text NOT NULL CHECK (operation IN ('seal','compress','upload','verify','reclaim')),
    state text NOT NULL DEFAULT 'queued' CHECK (state IN ('queued','leased','complete','failed')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    lease_owner text,
    lease_token text,
    lease_until timestamptz,
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (topology, sequence, operation)
);
CREATE INDEX observation_maintenance_claim_idx ON observation_maintenance_tasks(next_attempt_at, id)
    WHERE state IN ('queued','leased');
