-- A release intent whose run failed on its worker used to stay failed for
-- good. It is now attempted again as a new row with its own operation key,
-- while the failed row stays as history. One intent can therefore have
-- several rows, told apart by the attempt number.
ALTER TABLE assignment_runtime_operations
    ADD COLUMN retry integer NOT NULL DEFAULT 0 CHECK (retry >= 0),
    DROP CONSTRAINT assignment_runtime_operations_assignment_id_generation_inte_key,
    ADD CONSTRAINT assignment_runtime_operations_intent_attempt_key
        UNIQUE (assignment_id, generation, intent, intent_revision, retry),
    ADD CONSTRAINT assignment_runtime_operations_retry_release_check
        CHECK (retry = 0 OR intent <> 'apply');
