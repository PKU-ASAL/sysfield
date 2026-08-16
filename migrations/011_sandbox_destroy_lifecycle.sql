ALTER TABLE sandboxes
    DROP CONSTRAINT IF EXISTS sandboxes_state_check;

ALTER TABLE sandboxes
    ADD CONSTRAINT sandboxes_state_check CHECK (
        state IN ('pending','provisioning','initializing','verifying','ready','quarantined','destroying','destroyed','destroy_failed')
    );
