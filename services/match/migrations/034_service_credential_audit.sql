-- Preserve administrator reasons for cross-issuer service credential operations.
ALTER TABLE security_events ADD COLUMN metadata jsonb NOT NULL DEFAULT '{}';
