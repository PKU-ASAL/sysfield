CREATE TABLE provisioned_packages (
 assignment_id TEXT PRIMARY KEY REFERENCES assignments(id) ON DELETE CASCADE,
 assignment_version BIGINT NOT NULL,
 expires_at TIMESTAMPTZ NOT NULL,
 encrypted_payload BYTEA NOT NULL
);
