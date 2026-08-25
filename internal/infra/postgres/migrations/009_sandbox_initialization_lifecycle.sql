ALTER TABLE sandboxes
    DROP CONSTRAINT IF EXISTS sandboxes_state_check;

ALTER TABLE sandboxes
    ADD CONSTRAINT sandboxes_state_check CHECK (
        state IN ('pending','provisioning','initializing','verifying','ready','quarantined')
    );

ALTER TABLE generated_value_instances
    DROP CONSTRAINT IF EXISTS generated_value_instances_state_check,
    DROP CONSTRAINT IF EXISTS generated_values_retired_time_check;

ALTER TABLE generated_value_instances
    ADD CONSTRAINT generated_value_instances_state_check CHECK (state IN ('active','verified','retired')),
    ADD CONSTRAINT generated_values_retired_time_check CHECK (
        (state IN ('active','verified') AND retired_at IS NULL) OR
        (state='retired' AND retired_at IS NOT NULL)
    );
