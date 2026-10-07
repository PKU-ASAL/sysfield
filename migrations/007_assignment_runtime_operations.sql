CREATE TABLE assignment_runtime_operations (
    id text PRIMARY KEY DEFAULT gen_random_uuid()::text,
    assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    generation integer NOT NULL CHECK (generation >= 0),
    intent_revision bigint NOT NULL CHECK (intent_revision > 0),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0),
    intent text NOT NULL CHECK (intent IN ('destroy','suspend','archive','rebuild','apply')),
    topology text NOT NULL,
    operation_key text NOT NULL UNIQUE,
    external_ref text,
    apply_revision text,
    input_digest text,
    apply_deadline timestamptz,
    CHECK (intent <> 'apply' OR (apply_revision IS NOT NULL AND input_digest IS NOT NULL AND apply_deadline IS NOT NULL)),
    status text NOT NULL DEFAULT 'pending' CHECK (status IN ('pending','submitted','running','destroyed','deleting','succeeded','failed','apply_failed','resupply','handed_off','blocked')),
    attempts integer NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    next_attempt_at timestamptz NOT NULL DEFAULT now(),
    last_error text,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (assignment_id, generation, intent, intent_revision)
);

CREATE INDEX assignment_runtime_operations_due_idx
    ON assignment_runtime_operations (next_attempt_at, updated_at)
    WHERE status IN ('pending','submitted','running','destroyed','deleting','failed','resupply');

CREATE UNIQUE INDEX assignment_runtime_operations_unfinished_topology_idx
 ON assignment_runtime_operations(topology) WHERE status NOT IN ('succeeded','handed_off');
