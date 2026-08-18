CREATE TABLE preparation_cleanup_targets (
    id text PRIMARY KEY,
    preparation_id text NOT NULL REFERENCES preparations(id) ON DELETE CASCADE,
    preparation_item_id text NOT NULL REFERENCES preparation_items(id) ON DELETE CASCADE,
    attempt_id text NOT NULL UNIQUE REFERENCES preparation_attempts(id) ON DELETE CASCADE,
    sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE RESTRICT,
    sandbox_generation bigint NOT NULL CHECK (sandbox_generation > 0),
    state text NOT NULL CHECK (state IN ('pending', 'cleaning', 'cleaned', 'blocked')),
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    completed_at timestamptz,
    UNIQUE (sandbox_id, sandbox_generation),
    CHECK (
        (state = 'cleaned' AND completed_at IS NOT NULL) OR
        (state <> 'cleaned' AND completed_at IS NULL)
    )
);

CREATE INDEX preparation_cleanup_targets_preparation_state
    ON preparation_cleanup_targets(preparation_id, state, id);

INSERT INTO preparation_cleanup_targets(
    id, preparation_id, preparation_item_id, attempt_id,
    sandbox_id, sandbox_generation, state, created_at, updated_at, completed_at
)
SELECT
    'cleanup:' || pa.id,
    pi.preparation_id,
    pa.preparation_item_id,
    pa.id,
    pa.sandbox_id,
    pa.sandbox_generation,
    CASE WHEN s.state = 'destroyed' AND nl.state = 'cooling' THEN 'cleaned' ELSE 'pending' END,
    pa.created_at,
    now(),
    CASE WHEN s.state = 'destroyed' AND nl.state = 'cooling' THEN now() ELSE NULL END
FROM preparation_attempts pa
JOIN preparation_items pi ON pi.id = pa.preparation_item_id
JOIN sandboxes s ON s.id = pa.sandbox_id AND s.generation = pa.sandbox_generation
LEFT JOIN network_leases nl ON nl.sandbox_id = pa.sandbox_id AND nl.generation = pa.sandbox_generation
ON CONFLICT (attempt_id) DO NOTHING;
