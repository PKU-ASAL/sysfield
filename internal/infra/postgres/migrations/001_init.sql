-- Single-baseline schema. No incremental history, no legacy backfill steps:
-- every table is created once in its final shape.

CREATE TABLE scenario_revisions (
    id text PRIMARY KEY,
    scenario_id text NOT NULL,
    provider text NOT NULL,
    source text NOT NULL,
    digest text NOT NULL,
    content bytea NOT NULL,
    created_at timestamptz NOT NULL,
    bundle_digest text,
    bundle_ref text,
    bundle_size bigint,
    manifest_version integer,
    UNIQUE (scenario_id, digest),
    UNIQUE (id, provider),
    CONSTRAINT scenario_revisions_bundle_complete CHECK (
        (bundle_digest IS NULL AND bundle_ref IS NULL AND bundle_size IS NULL AND manifest_version IS NULL)
        OR
        (bundle_digest IS NOT NULL AND bundle_ref IS NOT NULL AND bundle_size > 0 AND manifest_version > 0)
    )
);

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
    preparation_lane text NOT NULL DEFAULT 'parallel' CHECK (preparation_lane IN ('parallel', 'serialized')),
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE sandboxes (
    id text PRIMARY KEY,
    revision_id text NOT NULL,
    provider text NOT NULL,
    generation bigint NOT NULL CHECK (generation > 0),
    state text NOT NULL,
    provider_handle jsonb,
    provider_operation jsonb,
    provider_instance_key text,
    quarantine_reason text NOT NULL DEFAULT '',
    version bigint NOT NULL CHECK (version >= 0),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    CONSTRAINT sandboxes_state_check CHECK (
        state IN ('pending','provisioning','initializing','verifying','ready','quarantined','destroying','destroyed','destroy_failed')
    ),
    FOREIGN KEY (revision_id, provider) REFERENCES scenario_revisions (id, provider)
);

CREATE UNIQUE INDEX sandboxes_provider_instance_key
    ON sandboxes (provider, provider_instance_key)
    WHERE provider_instance_key IS NOT NULL;

CREATE TABLE provider_operations (
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE CASCADE,
    external_id text NOT NULL,
    status text NOT NULL,
    payload jsonb NOT NULL,
    provider text NOT NULL,
    updated_at timestamptz NOT NULL,
    PRIMARY KEY (sandbox_id, external_id),
    UNIQUE (provider, external_id)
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

CREATE TABLE job_intents (
    job_key text PRIMARY KEY,
    job_type text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    claimed_until timestamptz,
    dispatched_at timestamptz,
    claim_token text,
    failed_at timestamptz,
    error text
);

CREATE TABLE competitions (
    id text PRIMARY KEY,
    name text NOT NULL,
    state text NOT NULL,
    version bigint NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    frozen_at timestamptz,
    opened_at timestamptz,
    ended_at timestamptz,
    retain_until timestamptz
);

CREATE TABLE competition_teams (
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
    team_id text NOT NULL REFERENCES teams(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (competition_id, team_id)
);

CREATE TABLE preflight_reports (
    id text PRIMARY KEY,
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
    frozen_version bigint NOT NULL,
    passed boolean NOT NULL,
    checks jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    UNIQUE (id, competition_id, frozen_version)
);

CREATE TABLE preparations (
    id text PRIMARY KEY,
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
    frozen_version bigint NOT NULL,
    preflight_id text NOT NULL,
    state text NOT NULL,
    expected_items integer NOT NULL,
    version bigint NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (competition_id, frozen_version),
    FOREIGN KEY (preflight_id, competition_id, frozen_version)
        REFERENCES preflight_reports(id, competition_id, frozen_version) ON DELETE RESTRICT
);

CREATE TABLE competition_challenges (
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
    challenge_id text NOT NULL REFERENCES challenges(id) ON DELETE RESTRICT,
    revision_id text NOT NULL REFERENCES scenario_revisions(id) ON DELETE RESTRICT,
    preparation_lane text NOT NULL DEFAULT 'parallel' CHECK (preparation_lane IN ('parallel', 'serialized')),
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (competition_id, challenge_id)
);

CREATE TABLE preparation_items (
    id text PRIMARY KEY,
    preparation_id text NOT NULL REFERENCES preparations(id) ON DELETE CASCADE,
    team_id text NOT NULL,
    challenge_id text NOT NULL,
    sandbox_id text,
    sandbox_generation bigint,
    stage text NOT NULL,
    failure_class text,
    failure_message text,
    attempt integer NOT NULL DEFAULT 0,
    version bigint NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (preparation_id, team_id, challenge_id)
);

CREATE TABLE preparation_attempts (
    id text PRIMARY KEY,
    preparation_item_id text NOT NULL REFERENCES preparation_items(id) ON DELETE CASCADE,
    attempt integer NOT NULL CHECK (attempt > 0),
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE RESTRICT,
    sandbox_generation bigint NOT NULL CHECK (sandbox_generation > 0),
    state text NOT NULL,
    created_at timestamptz NOT NULL,
    retired_at timestamptz,
    UNIQUE (preparation_item_id, attempt),
    UNIQUE (sandbox_id, sandbox_generation)
);

CREATE TABLE assignments (
    id text PRIMARY KEY,
    team_id text NOT NULL REFERENCES teams(id) ON DELETE RESTRICT,
    challenge_id text NOT NULL REFERENCES challenges(id) ON DELETE RESTRICT,
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE RESTRICT,
    competition_id text REFERENCES competitions(id) ON DELETE RESTRICT,
    preparation_id text REFERENCES preparations(id) ON DELETE RESTRICT,
    sandbox_generation bigint,
    version bigint NOT NULL DEFAULT 1,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX assignments_competition_team_challenge
    ON assignments(competition_id, team_id, challenge_id)
    WHERE competition_id IS NOT NULL;

CREATE UNIQUE INDEX assignments_selected_sandbox ON assignments(sandbox_id);

CREATE TABLE canary_assignments (
    id text PRIMARY KEY,
    assignment_id text NOT NULL UNIQUE REFERENCES assignments(id) ON DELETE CASCADE,
    sandbox_id text NOT NULL,
    generation bigint NOT NULL,
    instance_id text NOT NULL,
    archived_at timestamptz,
    retained_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT canary_assignments_retention_window CHECK (
        retained_until IS NULL OR archived_at IS NULL OR retained_until >= archived_at
    )
);

CREATE INDEX canary_assignments_retention ON canary_assignments(retained_until) WHERE archived_at IS NOT NULL;

CREATE TABLE submissions (
    id text PRIMARY KEY,
    assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    team_id text NOT NULL,
    challenge_id text NOT NULL,
    canary_id text NOT NULL,
    state text NOT NULL,
    idempotency_key text NOT NULL,
    archived_at timestamptz,
    retained_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (assignment_id, idempotency_key),
    CONSTRAINT submissions_retention_window CHECK (
        retained_until IS NULL OR archived_at IS NULL OR retained_until >= archived_at
    )
);

CREATE INDEX submissions_retention ON submissions(retained_until) WHERE archived_at IS NOT NULL;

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

CREATE UNIQUE INDEX access_leases_one_active_sandbox_peer
    ON access_leases (sandbox_id, client_public_key)
    WHERE state IN ('requested','configuring','active','revoking');

CREATE UNIQUE INDEX access_leases_live_client_address_unique
    ON access_leases (client_address)
    WHERE state IN ('requested','configuring','active','revoking','failed');

CREATE TABLE access_profiles (
    token_hash text PRIMARY KEY,
    lease_id text NOT NULL REFERENCES access_leases(id) ON DELETE CASCADE,
    secret_ref text NOT NULL,
    expires_at timestamptz NOT NULL,
    consumed_at timestamptz,
    created_at timestamptz NOT NULL
);

CREATE INDEX access_profiles_lease_idx ON access_profiles (lease_id);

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

CREATE TABLE access_profile_cleanups (
    secret_ref text PRIMARY KEY,
    lease_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX access_profile_cleanups_lease_idx
    ON access_profile_cleanups (lease_id, secret_ref);

CREATE TABLE competition_commands (
    subject_type text NOT NULL,
    subject_id text NOT NULL,
    idempotency_key text NOT NULL,
    result jsonb NOT NULL,
    request_digest text,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_type, subject_id, idempotency_key),
    CONSTRAINT competition_commands_request_digest_check CHECK (request_digest IS NULL OR request_digest ~ '^[a-f0-9]{64}$')
);

CREATE TABLE initializations (
    id text PRIMARY KEY,
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE CASCADE,
    generation bigint NOT NULL CHECK (generation > 0),
    revision_id text NOT NULL REFERENCES scenario_revisions(id),
    state text NOT NULL,
    version bigint NOT NULL DEFAULT 0,
    bundle_digest text NOT NULL,
    attempt integer NOT NULL DEFAULT 0,
    last_error_class text NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (sandbox_id, generation),
    CONSTRAINT initializations_state_check CHECK (state IN ('pending','running','verifying','verified','failed')),
    CONSTRAINT initializations_version_check CHECK (version >= 0),
    CONSTRAINT initializations_attempt_check CHECK (attempt >= 0),
    CONSTRAINT initializations_bundle_digest_check CHECK (bundle_digest ~ '^[0-9a-f]{64}$')
);

CREATE TABLE generated_value_instances (
    id text PRIMARY KEY,
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE CASCADE,
    generation bigint NOT NULL CHECK (generation > 0),
    definition_key text NOT NULL,
    purpose text NOT NULL,
    secret_ref text NOT NULL,
    digest text NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    definition_digest text NOT NULL CHECK (definition_digest ~ '^[0-9a-f]{64}$'),
    state text NOT NULL CHECK (state IN ('active','verified','retired')),
    created_at timestamptz NOT NULL,
    retired_at timestamptz,
    UNIQUE (sandbox_id, generation, definition_key),
    CONSTRAINT generated_values_purpose_check CHECK (purpose IN ('canary','credential','opaque')),
    CONSTRAINT generated_values_retired_time_check CHECK (
        (state IN ('active','verified') AND retired_at IS NULL) OR
        (state='retired' AND retired_at IS NOT NULL)
    )
);

CREATE TABLE network_leases (
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE RESTRICT,
    generation bigint NOT NULL CHECK (generation > 0),
    provider text NOT NULL CHECK (provider <> ''),
    address_space cidr NOT NULL,
    subnet_cidr cidr NOT NULL,
    state text NOT NULL,
    created_at timestamptz NOT NULL,
    released_at timestamptz,
    reusable_at timestamptz,
    PRIMARY KEY (sandbox_id, generation),
    CHECK (family(address_space) = 4),
    CHECK (family(subnet_cidr) = 4 AND masklen(subnet_cidr) = 24),
    CHECK (address_space >>= subnet_cidr),
    CONSTRAINT network_leases_state_check CHECK (state IN ('active','cooling','reusable')),
    CONSTRAINT network_leases_lifecycle_check CHECK (
        (state = 'active' AND released_at IS NULL AND reusable_at IS NULL) OR
        (state IN ('cooling','reusable') AND released_at IS NOT NULL AND reusable_at IS NOT NULL
            AND released_at >= created_at AND reusable_at > released_at)
    )
);

CREATE UNIQUE INDEX network_leases_live_subnet_unique
    ON network_leases(provider, address_space, subnet_cidr)
    WHERE state IN ('active','cooling');

CREATE UNIQUE INDEX network_leases_one_active_per_sandbox
    ON network_leases(sandbox_id)
    WHERE state = 'active';

CREATE TABLE observation_sources (
    id text PRIMARY KEY,
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
    team_id text NOT NULL,
    challenge_id text NOT NULL,
    assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    sandbox_id text NOT NULL,
    generation bigint NOT NULL CHECK (generation > 0),
    node_id text NOT NULL DEFAULT '',
    source_type text NOT NULL,
    status text NOT NULL,
    correlation_id text NOT NULL,
    external_ref text NOT NULL DEFAULT '',
    failure_class text NOT NULL DEFAULT '',
    window_start timestamptz,
    window_end timestamptz,
    archived_at timestamptz,
    retained_until timestamptz,
    updated_at timestamptz NOT NULL,
    UNIQUE (assignment_id, source_type, correlation_id),
    CONSTRAINT observation_sources_retention_window CHECK (
        retained_until IS NULL OR archived_at IS NULL OR retained_until >= archived_at
    )
);

CREATE INDEX observation_sources_competition ON observation_sources(competition_id, source_type, status);
CREATE INDEX observation_sources_retention ON observation_sources(retained_until) WHERE archived_at IS NOT NULL;

CREATE TABLE preparation_abort_operations (
    id text PRIMARY KEY,
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE RESTRICT,
    preparation_id text NOT NULL UNIQUE REFERENCES preparations(id) ON DELETE RESTRICT,
    state text NOT NULL CHECK (state IN ('aborting', 'blocked', 'aborted')),
    request_digest text NOT NULL CHECK (request_digest ~ '^[a-f0-9]{64}$'),
    reason text NOT NULL CHECK (octet_length(reason) BETWEEN 1 AND 512),
    target_count integer NOT NULL CHECK (target_count >= 0),
    blocked_count integer NOT NULL DEFAULT 0 CHECK (blocked_count >= 0 AND blocked_count <= target_count),
    version bigint NOT NULL CHECK (version > 0),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    completed_at timestamptz,
    CHECK (
        (state = 'aborted' AND completed_at IS NOT NULL) OR
        (state <> 'aborted' AND completed_at IS NULL)
    )
);

CREATE INDEX preparation_abort_operations_state
    ON preparation_abort_operations(state, updated_at, id);

CREATE TABLE preparation_cleanup_targets (
    id text PRIMARY KEY,
    preparation_id text NOT NULL REFERENCES preparations(id) ON DELETE CASCADE,
    preparation_item_id text NOT NULL REFERENCES preparation_items(id) ON DELETE CASCADE,
    attempt_id text NOT NULL UNIQUE REFERENCES preparation_attempts(id) ON DELETE CASCADE,
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE RESTRICT,
    sandbox_generation bigint NOT NULL CHECK (sandbox_generation > 0),
    abort_operation_id text REFERENCES preparation_abort_operations(id) ON DELETE RESTRICT,
    state text NOT NULL CHECK (state IN ('pending', 'cleaning', 'cleaned', 'blocked')),
    blocked_class text,
    blocked_message text,
    destroy_generation bigint,
    retry_destroy boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    completed_at timestamptz,
    UNIQUE (sandbox_id, sandbox_generation),
    CONSTRAINT preparation_cleanup_targets_destroy_generation_check CHECK (destroy_generation IS NULL OR destroy_generation > sandbox_generation),
    CONSTRAINT preparation_cleanup_targets_blocked_details_check CHECK (
        (state = 'blocked' AND blocked_class IS NOT NULL AND blocked_class <> '' AND octet_length(blocked_class) <= 64
            AND blocked_message IS NOT NULL AND blocked_message <> '' AND octet_length(blocked_message) <= 256) OR
        (state <> 'blocked' AND blocked_class IS NULL AND blocked_message IS NULL)
    ),
    CHECK (
        (state = 'cleaned' AND completed_at IS NOT NULL) OR
        (state <> 'cleaned' AND completed_at IS NULL)
    )
);

CREATE INDEX preparation_cleanup_targets_preparation_state
    ON preparation_cleanup_targets(preparation_id, state, id);

CREATE INDEX preparation_cleanup_targets_abort_state
    ON preparation_cleanup_targets(abort_operation_id, state, id)
    WHERE abort_operation_id IS NOT NULL;

CREATE TABLE audit_events (
    id bigserial PRIMARY KEY,
    actor_type text NOT NULL CHECK (actor_type IN ('admin','team','system')),
    actor_id text NOT NULL,
    action text NOT NULL,
    resource_type text NOT NULL,
    resource_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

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
    physical_cpu bigint NOT NULL DEFAULT 0 CHECK (physical_cpu >= 0),
    cpu_overcommit_ratio bigint NOT NULL DEFAULT 1 CHECK (cpu_overcommit_ratio BETWEEN 1 AND 16),
    guest_exec_at timestamptz,
    guest_file_at timestamptz,
    observed_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL CHECK (expires_at > observed_at),
    CHECK (guest_exec_at IS NULL OR guest_exec_at <= observed_at + interval '30 seconds'),
    CHECK (guest_file_at IS NULL OR guest_file_at <= observed_at + interval '30 seconds')
);

CREATE INDEX infrastructure_evidence_expiry_idx ON infrastructure_evidence(expires_at);

CREATE FUNCTION reject_competition_revision_snapshot_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.revision_id IS DISTINCT FROM OLD.revision_id THEN
        RAISE EXCEPTION 'competition challenge revision snapshot is immutable';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER competition_challenges_revision_snapshot_immutable
BEFORE UPDATE OF revision_id ON competition_challenges
FOR EACH ROW EXECUTE FUNCTION reject_competition_revision_snapshot_update();

CREATE FUNCTION reject_competition_preparation_lane_snapshot_update()
RETURNS trigger
LANGUAGE plpgsql
AS $$
BEGIN
    IF NEW.preparation_lane IS DISTINCT FROM OLD.preparation_lane THEN
        RAISE EXCEPTION 'competition challenge preparation lane snapshot is immutable';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER competition_challenges_preparation_lane_snapshot_immutable
BEFORE UPDATE OF preparation_lane ON competition_challenges
FOR EACH ROW EXECUTE FUNCTION reject_competition_preparation_lane_snapshot_update();
