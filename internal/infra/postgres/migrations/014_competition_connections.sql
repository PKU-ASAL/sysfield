CREATE TABLE teams (
    id text PRIMARY KEY,
    name text NOT NULL CHECK (name <> ''),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE challenges (
    id text PRIMARY KEY,
    name text NOT NULL CHECK (name <> ''),
    revision_id text NOT NULL REFERENCES scenario_revisions(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE assignments (
    id text PRIMARY KEY,
    team_id text NOT NULL REFERENCES teams(id) ON DELETE RESTRICT,
    challenge_id text NOT NULL REFERENCES challenges(id) ON DELETE RESTRICT,
    sandbox_id text NOT NULL UNIQUE REFERENCES sandboxes(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (team_id, challenge_id)
);

CREATE TABLE connections (
    id text PRIMARY KEY,
    assignment_id text NOT NULL UNIQUE REFERENCES assignments(id) ON DELETE RESTRICT,
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE RESTRICT,
    current_lease_id text REFERENCES access_leases(id) ON DELETE RESTRICT,
    pending_lease_id text REFERENCES access_leases(id) ON DELETE RESTRICT,
    state text NOT NULL CHECK (state IN ('configuring','active','rotating','revoking','revoked','failed')),
    expires_at timestamptz NOT NULL,
    version bigint NOT NULL CHECK (version >= 0),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CHECK (current_lease_id IS NULL OR current_lease_id <> pending_lease_id)
);

CREATE UNIQUE INDEX connections_current_lease_unique ON connections(current_lease_id) WHERE current_lease_id IS NOT NULL;
CREATE UNIQUE INDEX connections_pending_lease_unique ON connections(pending_lease_id) WHERE pending_lease_id IS NOT NULL;

CREATE TABLE audit_events (
    id bigserial PRIMARY KEY,
    actor_type text NOT NULL CHECK (actor_type IN ('admin','team','system')),
    actor_id text NOT NULL,
    action text NOT NULL,
    resource_type text NOT NULL,
    resource_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
