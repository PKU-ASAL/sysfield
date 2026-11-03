-- Admin locks are independent of contestant-selected inactivity.
ALTER TABLE assignments ADD COLUMN admin_paused boolean NOT NULL DEFAULT false;
ALTER TABLE assignments ADD COLUMN admin_archived_at timestamptz;
ALTER TABLE assignments ADD CONSTRAINT assignments_admin_pause_inactive CHECK (NOT admin_paused OR NOT active);
ALTER TABLE assignments ADD CONSTRAINT assignments_admin_archive_retired CHECK (admin_archived_at IS NULL OR (retired_at IS NOT NULL AND NOT active));
CREATE TABLE assignment_admin_operations (
 assignment_id text NOT NULL REFERENCES assignments(id),
 idempotency_key text NOT NULL,
 operation text NOT NULL CHECK (operation IN ('pause','resume','archive')),
 reason text NOT NULL,
 actor text NOT NULL,
 expected_generation integer NOT NULL,
 expected_version bigint NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (assignment_id,idempotency_key)
);
