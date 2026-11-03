-- Extend the independently deployable destroy journal without rewriting 007.
ALTER TABLE assignment_runtime_operations
    ADD COLUMN apply_revision text,
    ADD COLUMN input_digest text,
    ADD COLUMN apply_deadline timestamptz,
    ADD CONSTRAINT assignment_runtime_operations_apply_payload_check
        CHECK (intent <> 'apply' OR
            (apply_revision IS NOT NULL AND input_digest IS NOT NULL AND apply_deadline IS NOT NULL));

ALTER TABLE assignment_runtime_operations
    DROP CONSTRAINT assignment_runtime_operations_intent_check,
    ADD CONSTRAINT assignment_runtime_operations_intent_check
        CHECK (intent IN ('destroy','suspend','archive','rebuild','apply')),
    DROP CONSTRAINT assignment_runtime_operations_status_check,
    ADD CONSTRAINT assignment_runtime_operations_status_check
        CHECK (status IN ('pending','submitted','running','destroyed','deleting',
                         'succeeded','failed','apply_failed','resupply','handed_off','blocked'));

DROP INDEX assignment_runtime_operations_due_idx;
CREATE INDEX assignment_runtime_operations_due_idx
    ON assignment_runtime_operations (next_attempt_at, updated_at)
    WHERE status IN ('pending','submitted','running','destroyed','deleting','failed','resupply');

DROP INDEX assignment_runtime_operations_unfinished_topology_idx;
CREATE UNIQUE INDEX assignment_runtime_operations_unfinished_topology_idx
    ON assignment_runtime_operations(topology)
    WHERE status NOT IN ('succeeded','handed_off');
