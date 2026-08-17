CREATE TABLE connection_operations (
    operation text NOT NULL CHECK (operation IN ('create','rotate','retry')),
    assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE RESTRICT,
    connection_id text NOT NULL REFERENCES connections(id) ON DELETE CASCADE,
    lease_id text NOT NULL REFERENCES access_leases(id) ON DELETE RESTRICT,
    profile_token_hash text NOT NULL CHECK (length(profile_token_hash) = 64),
    idempotency_key_hash text NOT NULL CHECK (length(idempotency_key_hash) = 64),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (operation, connection_id, idempotency_key_hash)
);

CREATE UNIQUE INDEX connection_operations_create_assignment_key
    ON connection_operations (assignment_id, idempotency_key_hash)
    WHERE operation = 'create';
