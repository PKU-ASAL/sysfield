CREATE TABLE infrastructure_evidence (
    revision_id text PRIMARY KEY REFERENCES scenario_revisions(id) ON DELETE CASCADE,
    revision_digest text NOT NULL CHECK (revision_digest ~ '^[a-f0-9]{64}$'),
    config_digest text NOT NULL CHECK (config_digest ~ '^[a-f0-9]{64}$'),
    agent_id text NOT NULL CHECK (agent_id <> ''),
    decision text NOT NULL CHECK (decision IN ('ready','indeterminate','invalid')),
    plan_valid boolean NOT NULL,
    plan_applicable boolean NOT NULL,
    envelope_complete boolean NOT NULL,
    capabilities text[] NOT NULL DEFAULT '{}',
    required_cpu bigint NOT NULL CHECK (required_cpu >= 0),
    available_cpu bigint NOT NULL CHECK (available_cpu >= 0),
    required_memory bigint NOT NULL CHECK (required_memory >= 0),
    available_memory bigint NOT NULL CHECK (available_memory >= 0),
    required_disk bigint NOT NULL CHECK (required_disk >= 0),
    available_disk bigint NOT NULL CHECK (available_disk >= 0),
    required_artifact bigint NOT NULL CHECK (required_artifact >= 0),
    available_artifact bigint NOT NULL CHECK (available_artifact >= 0),
    guest_exec_at timestamptz,
    guest_file_at timestamptz,
    observed_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL CHECK (expires_at > observed_at),
    CHECK (guest_exec_at IS NULL OR guest_exec_at <= observed_at + interval '30 seconds'),
    CHECK (guest_file_at IS NULL OR guest_file_at <= observed_at + interval '30 seconds')
);

CREATE INDEX infrastructure_evidence_expiry_idx ON infrastructure_evidence(expires_at);
