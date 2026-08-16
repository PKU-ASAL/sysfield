CREATE TABLE access_leases (
    id text PRIMARY KEY,
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE RESTRICT,
    sandbox_generation bigint NOT NULL CHECK (sandbox_generation > 0),
    client_public_key text NOT NULL,
    key_fingerprint text NOT NULL,
    client_address inet NOT NULL,
    sandbox_cidr cidr NOT NULL,
    state text NOT NULL CHECK (state IN ('requested','configuring','active','revoking','revoked','failed')),
    expires_at timestamptz NOT NULL,
    revoked_at timestamptz,
    helper_operation text NOT NULL DEFAULT '',
    version bigint NOT NULL CHECK (version >= 0),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (client_public_key),
    CHECK (family(client_address) = 4),
    CHECK (family(sandbox_cidr) = 4)
);
CREATE UNIQUE INDEX access_leases_one_active_sandbox_peer ON access_leases (sandbox_id, client_public_key) WHERE state IN ('requested','configuring','active','revoking');
