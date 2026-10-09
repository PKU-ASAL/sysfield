CREATE TABLE reset_requests (
 id text PRIMARY KEY,
 assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
 idempotency_key text NOT NULL,
 requester_kind text NOT NULL,
 requester_subject text NOT NULL,
 status text NOT NULL CHECK (status IN ('pending','running','succeeded','failed','rejected')),
 reason text NOT NULL DEFAULT '',
 old_generation integer,
 new_generation integer,
 failure text,
 created_at timestamptz NOT NULL DEFAULT now(),
 updated_at timestamptz NOT NULL DEFAULT now(),
 UNIQUE (assignment_id,idempotency_key)
);
CREATE INDEX reset_requests_assignment_idx ON reset_requests(assignment_id,created_at DESC);
