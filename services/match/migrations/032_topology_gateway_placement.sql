-- Persist the public Sysbox placement together with Sysfield's configured
-- access gateway. Existing leases stay nullable so migrations never invent a
-- gateway; revoke rejects those rows explicitly and leaves them retryable.
CREATE TABLE topology_placements (
    topology       TEXT PRIMARY KEY,
    agent_id       TEXT NOT NULL,
    protocol       TEXT NOT NULL,
    gateway_id     TEXT NOT NULL,
    gateway_url    TEXT NOT NULL,
    generation     INTEGER NOT NULL,
    bound_at       TIMESTAMPTZ NOT NULL,
    observed_at    TIMESTAMPTZ NOT NULL
);

ALTER TABLE access_leases ADD COLUMN topology TEXT;
ALTER TABLE access_leases ADD COLUMN agent_id TEXT;
ALTER TABLE access_leases ADD COLUMN gateway_id TEXT;
ALTER TABLE access_leases ADD COLUMN gateway_url TEXT;
ALTER TABLE access_leases ADD COLUMN gateway_endpoint TEXT;

CREATE INDEX access_leases_pending_gateway_idx
    ON access_leases (assignment_id, gateway_id)
    WHERE revoked_at IS NULL;
