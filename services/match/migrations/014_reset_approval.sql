-- Requests created by the incomplete synchronous protocol cannot be safely
-- replayed. Retain evidence; require a clean request history for this test cutover.
DO $$ BEGIN
 IF EXISTS(SELECT 1 FROM reset_requests) THEN
  RAISE EXCEPTION 'reset recovery requires clean test request state; retain old instance evidence';
 END IF;
END $$;
ALTER TABLE reset_requests DROP CONSTRAINT reset_requests_status_check;
ALTER TABLE reset_requests ADD CONSTRAINT reset_requests_status_check CHECK(status IN ('awaiting_approval','pending','running','rebuilding','succeeded','failed','rejected'));
ALTER TABLE reset_requests
 ADD COLUMN requester_seat text REFERENCES match_seats(id),
 ADD COLUMN approved_by text,
 ADD COLUMN approved_at timestamptz,
 ADD COLUMN started_at timestamptz,
 ADD COLUMN last_attempt_at timestamptz,
 ADD COLUMN was_active boolean,
 ALTER COLUMN old_generation SET NOT NULL;
CREATE UNIQUE INDEX reset_requests_one_active ON reset_requests(assignment_id)
 WHERE status IN ('awaiting_approval','pending','running','rebuilding');
ALTER TABLE campaigns ADD CONSTRAINT reset_policy_bounds CHECK(reset_max<=10000 AND reset_cooldown_seconds<=31536000);
CREATE FUNCTION freeze_reset_policy() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF OLD.state<>'draft' AND (NEW.reset_max,NEW.reset_cooldown_seconds) IS DISTINCT FROM (OLD.reset_max,OLD.reset_cooldown_seconds) THEN
  RAISE EXCEPTION 'committed reset policy is immutable';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER reset_policy_frozen BEFORE UPDATE OF reset_max,reset_cooldown_seconds ON campaigns FOR EACH ROW EXECUTE FUNCTION freeze_reset_policy();
CREATE TABLE assignment_generations (
 assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
 generation integer NOT NULL CHECK(generation>=0),
 topology text NOT NULL,
 started_at timestamptz NOT NULL DEFAULT now(),
 ended_at timestamptz,
 reset_request_id text REFERENCES reset_requests(id),
 PRIMARY KEY(assignment_id,generation)
);
-- Existing trusted subnet/flag records prove an admitted generation. Do not
-- synthesize missing intermediate generations from a numeric range.
INSERT INTO assignment_generations(assignment_id,generation,topology,started_at)
 SELECT a.id,s.generation,regexp_replace(a.topology_name,'-g[0-9]+$','')||'-g'||s.generation,s.allocated_at
 FROM assignments a JOIN assignment_subnets s ON s.assignment_id=a.id ON CONFLICT DO NOTHING;
