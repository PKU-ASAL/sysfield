ALTER TABLE initializations
    ADD COLUMN bundle_digest text,
    ADD COLUMN attempt integer NOT NULL DEFAULT 0,
    ADD COLUMN last_error_class text NOT NULL DEFAULT '';

UPDATE initializations AS initialization
SET bundle_digest = COALESCE(revision.bundle_digest, revision.digest)
FROM scenario_revisions AS revision
WHERE initialization.revision_id = revision.id;

ALTER TABLE initializations
    ALTER COLUMN bundle_digest SET NOT NULL,
    ADD CONSTRAINT initializations_revision_fk FOREIGN KEY (revision_id) REFERENCES scenario_revisions(id),
    ADD CONSTRAINT initializations_state_check CHECK (state IN ('pending','running','verifying','verified','failed')),
    ADD CONSTRAINT initializations_version_check CHECK (version >= 0),
    ADD CONSTRAINT initializations_attempt_check CHECK (attempt >= 0),
    ADD CONSTRAINT initializations_bundle_digest_check CHECK (bundle_digest ~ '^[0-9a-f]{64}$');

ALTER TABLE generated_value_instances
    ADD COLUMN definition_digest text;

ALTER TABLE generated_value_instances
    ADD CONSTRAINT generated_values_definition_digest_check CHECK (definition_digest IS NULL OR definition_digest ~ '^[0-9a-f]{64}$'),
    ADD CONSTRAINT generated_values_purpose_check CHECK (purpose IN ('canary','credential','opaque')),
    ADD CONSTRAINT generated_values_retired_time_check CHECK (
        (state='active' AND retired_at IS NULL) OR
        (state='retired' AND retired_at IS NOT NULL)
    );
