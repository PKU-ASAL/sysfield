CREATE TABLE access_profile_cleanups (
    secret_ref text PRIMARY KEY,
    lease_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX access_profile_cleanups_lease_idx
    ON access_profile_cleanups (lease_id, secret_ref);
