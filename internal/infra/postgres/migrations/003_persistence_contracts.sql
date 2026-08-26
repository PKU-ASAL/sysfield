ALTER TABLE provider_operations ADD COLUMN provider text;
UPDATE provider_operations AS operation
SET provider = sandbox.provider
FROM sandboxes AS sandbox
WHERE sandbox.id = operation.sandbox_id;
ALTER TABLE provider_operations ALTER COLUMN provider SET NOT NULL;
ALTER TABLE provider_operations DROP CONSTRAINT provider_operations_external_id_key;
ALTER TABLE provider_operations ADD CONSTRAINT provider_operations_provider_external_id_key UNIQUE (provider, external_id);

ALTER TABLE scenario_revisions ADD CONSTRAINT scenario_revisions_id_provider_key UNIQUE (id, provider);
ALTER TABLE sandboxes DROP CONSTRAINT sandboxes_revision_id_fkey;
ALTER TABLE sandboxes ADD CONSTRAINT sandboxes_revision_provider_fkey
    FOREIGN KEY (revision_id, provider) REFERENCES scenario_revisions (id, provider);

CREATE TABLE job_intents (
    job_key text PRIMARY KEY,
    job_type text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamptz NOT NULL,
    claimed_until timestamptz,
    dispatched_at timestamptz
);
