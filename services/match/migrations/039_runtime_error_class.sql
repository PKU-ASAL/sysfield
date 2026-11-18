-- The runtime now separates the behavior contract from the diagnostic value:
-- error_class says what a consumer may do, error_code stays a bounded opaque
-- code. Keep both with the failed operation so diagnosis and export do not
-- have to re-derive one from the other.
ALTER TABLE assignment_runtime_operations
    ADD COLUMN error_class text NOT NULL DEFAULT '';
