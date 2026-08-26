ALTER TABLE competition_commands
    ADD COLUMN request_digest text;

ALTER TABLE competition_commands
    ADD CONSTRAINT competition_commands_request_digest_check
        CHECK (request_digest IS NULL OR request_digest ~ '^[a-f0-9]{64}$');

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

ALTER TABLE preparation_cleanup_targets
    ADD COLUMN abort_operation_id text REFERENCES preparation_abort_operations(id) ON DELETE RESTRICT,
    ADD COLUMN blocked_class text,
    ADD COLUMN blocked_message text,
    ADD COLUMN destroy_generation bigint,
    ADD COLUMN retry_destroy boolean NOT NULL DEFAULT false;

ALTER TABLE preparation_cleanup_targets
    ADD CONSTRAINT preparation_cleanup_targets_destroy_generation_check
        CHECK (destroy_generation IS NULL OR destroy_generation > sandbox_generation);

UPDATE preparation_cleanup_targets
SET blocked_class = 'legacy_blocked', blocked_message = 'cleanup ownership requires explicit retry'
WHERE state = 'blocked';

ALTER TABLE preparation_cleanup_targets
    ADD CONSTRAINT preparation_cleanup_targets_blocked_details_check CHECK (
        (state = 'blocked' AND blocked_class IS NOT NULL AND blocked_class <> '' AND octet_length(blocked_class) <= 64
            AND blocked_message IS NOT NULL AND blocked_message <> '' AND octet_length(blocked_message) <= 256) OR
        (state <> 'blocked' AND blocked_class IS NULL AND blocked_message IS NULL)
    );

CREATE INDEX preparation_cleanup_targets_abort_state
    ON preparation_cleanup_targets(abort_operation_id, state, id)
    WHERE abort_operation_id IS NOT NULL;
