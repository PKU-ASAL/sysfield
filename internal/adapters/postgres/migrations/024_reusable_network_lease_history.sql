ALTER TABLE network_leases
    DROP CONSTRAINT network_leases_provider_address_space_subnet_cidr_key,
    DROP CONSTRAINT network_leases_state_check,
    DROP CONSTRAINT network_leases_check1;

ALTER TABLE network_leases
    ADD CONSTRAINT network_leases_state_check
        CHECK (state IN ('active', 'cooling', 'reusable')),
    ADD CONSTRAINT network_leases_lifecycle_check
        CHECK (
            (state = 'active' AND released_at IS NULL AND reusable_at IS NULL) OR
            (state IN ('cooling', 'reusable') AND released_at IS NOT NULL AND reusable_at IS NOT NULL
                AND released_at >= created_at AND reusable_at > released_at)
        );

CREATE UNIQUE INDEX network_leases_live_subnet_unique
    ON network_leases(provider, address_space, subnet_cidr)
    WHERE state IN ('active', 'cooling');

UPDATE network_leases
SET state = 'reusable'
WHERE state = 'cooling' AND reusable_at <= now();

UPDATE job_intents AS intent
SET payload = jsonb_set(intent.payload, '{attempt}', to_jsonb(item.attempt), true)
FROM preparation_items AS item
WHERE intent.job_type = 'prepare_competition_item'
  AND NOT (intent.payload ? 'attempt')
  AND intent.dispatched_at IS NULL
  AND intent.failed_at IS NULL
  AND intent.payload->>'item_id' = item.id;

-- An upgrade can find jobs that an older dispatcher already inserted into
-- River. Resolve those jobs to the attempt that existed when each job was
-- created; using the item's current attempt would let stale jobs cross a
-- replacement fence. River is migrated after CyberField on a fresh install,
-- so the relation is intentionally optional here.
DO $migration$
BEGIN
    IF to_regclass('river_job') IS NOT NULL THEN
        EXECUTE $backfill$
            UPDATE river_job AS job
            SET args = jsonb_set(
                job.args,
                '{attempt}',
                to_jsonb((
                    SELECT attempt.attempt
                    FROM preparation_attempts AS attempt
                    WHERE attempt.preparation_item_id = job.args->>'item_id'
                      AND attempt.created_at <= job.created_at
                    ORDER BY attempt.created_at DESC, attempt.attempt DESC
                    LIMIT 1
                )),
                true
            )
            WHERE job.kind = 'prepare_competition_item'
              AND NOT (job.args ? 'attempt')
              AND EXISTS (
                  SELECT 1
                  FROM preparation_attempts AS attempt
                  WHERE attempt.preparation_item_id = job.args->>'item_id'
                    AND attempt.created_at <= job.created_at
              )
        $backfill$;
    END IF;
END
$migration$;

-- Reusable rows are release evidence owned by the same durable Sandbox row.
-- They are retained for that aggregate's lifetime and are purged together by
-- the terminal archive retention workflow, never by the hot-path allocator.
