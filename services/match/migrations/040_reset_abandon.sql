-- A reset may be abandoned after its old-generation cleanup cannot be proved.
-- The request stops blocking, but the old generation stays quarantined and its
-- release intent remains in the runtime journal.
ALTER TABLE reset_requests DROP CONSTRAINT reset_requests_status_check;
ALTER TABLE reset_requests ADD CONSTRAINT reset_requests_status_check
 CHECK(status IN ('awaiting_approval','pending','running','rebuilding','succeeded','failed','rejected','abandoned'));
ALTER TABLE reset_requests
 ADD COLUMN abandoned_by text,
 ADD COLUMN abandoned_at timestamptz,
 ADD COLUMN abandon_reason text;

-- Quarantine is per generation, not per assignment: a later generation may be
-- created while the old one is still awaiting authoritative release evidence.
ALTER TABLE assignment_generations
 ADD COLUMN quarantined_at timestamptz,
 ADD COLUMN quarantine_reason text,
 ADD COLUMN quarantine_cleared_at timestamptz;
