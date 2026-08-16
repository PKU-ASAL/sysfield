CREATE TABLE access_profiles (
    token_hash text PRIMARY KEY,
    lease_id text NOT NULL REFERENCES access_leases(id) ON DELETE CASCADE,
    profile text NOT NULL,
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL
);
CREATE INDEX access_profiles_lease_idx ON access_profiles (lease_id);
