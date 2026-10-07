CREATE TABLE assignment_runtime_operations (
    id text PRIMARY KEY DEFAULT gen_random_uuid()::text,
    assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    generation integer NOT NULL CHECK (generation >= 0),
    intent text NOT NULL CHECK (intent IN ('destroy','suspend','archive')),
    topology text NOT NULL,
    operation_key text NOT NULL UNIQUE,
    external_ref text,
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','submitted','running','succeeded','failed')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (assignment_id, generation, intent)
);

CREATE INDEX assignment_runtime_operations_due_idx
    ON assignment_runtime_operations (next_attempt_at, updated_at)
    WHERE status IN ('pending','submitted','running','failed');
