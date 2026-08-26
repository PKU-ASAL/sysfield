-- Migration 021 originally joined the mutable Sandbox generation to the
-- immutable attempt generation. BeginDestroy advances the Sandbox generation,
-- so already-destroyed attempts were omitted. Backfill those targets without
-- changing targets that 021 created successfully.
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
JOIN sandboxes s ON s.id = pa.sandbox_id
LEFT JOIN network_leases nl ON nl.sandbox_id = pa.sandbox_id AND nl.generation = pa.sandbox_generation
ON CONFLICT (attempt_id) DO NOTHING;
