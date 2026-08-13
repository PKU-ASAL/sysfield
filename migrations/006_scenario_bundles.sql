ALTER TABLE scenario_revisions
    ADD COLUMN bundle_digest text,
    ADD COLUMN bundle_ref text,
    ADD COLUMN bundle_size bigint,
    ADD COLUMN manifest_version integer;

ALTER TABLE scenario_revisions ADD CONSTRAINT scenario_revisions_bundle_complete CHECK (
    (bundle_digest IS NULL AND bundle_ref IS NULL AND bundle_size IS NULL AND manifest_version IS NULL)
    OR
    (bundle_digest IS NOT NULL AND bundle_ref IS NOT NULL AND bundle_size > 0 AND manifest_version > 0)
);
