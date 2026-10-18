CREATE TABLE archived_exports (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    campaign_id text NOT NULL REFERENCES campaigns(id),
    requested_by uuid NOT NULL REFERENCES users(id),
    status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','ready','failed')),
    created_at timestamptz NOT NULL DEFAULT now(),
    started_at timestamptz,
    finished_at timestamptz,
    artifact_bytes bigint,
    artifact_sha256 text,
    failure text,
    download_token_hash text,
    download_token_expires_at timestamptz
);

CREATE INDEX archived_exports_queue_idx ON archived_exports(created_at) WHERE status='queued';
CREATE UNIQUE INDEX archived_exports_one_live_per_campaign ON archived_exports(campaign_id)
    WHERE status IN ('queued','running','ready');
