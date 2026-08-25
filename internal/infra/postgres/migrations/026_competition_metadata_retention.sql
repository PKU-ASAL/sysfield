ALTER TABLE observation_sources
    ADD COLUMN archived_at timestamptz,
    ADD COLUMN retained_until timestamptz,
    ADD CONSTRAINT observation_sources_retention_window CHECK (
        retained_until IS NULL OR archived_at IS NULL OR retained_until >= archived_at
    );

ALTER TABLE canary_assignments
    ADD COLUMN archived_at timestamptz,
    ADD COLUMN retained_until timestamptz,
    ADD CONSTRAINT canary_assignments_retention_window CHECK (
        retained_until IS NULL OR archived_at IS NULL OR retained_until >= archived_at
    );

ALTER TABLE submissions
    ADD COLUMN archived_at timestamptz,
    ADD COLUMN retained_until timestamptz,
    ADD CONSTRAINT submissions_retention_window CHECK (
        retained_until IS NULL OR archived_at IS NULL OR retained_until >= archived_at
    );

CREATE INDEX observation_sources_retention ON observation_sources(retained_until) WHERE archived_at IS NOT NULL;
CREATE INDEX canary_assignments_retention ON canary_assignments(retained_until) WHERE archived_at IS NOT NULL;
CREATE INDEX submissions_retention ON submissions(retained_until) WHERE archived_at IS NOT NULL;
