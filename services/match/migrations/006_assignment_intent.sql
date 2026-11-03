-- Business intent identity is distinct from projection/CAS version. A suspend
-- revision survives reactivation so the old destroy can be finished safely.
ALTER TABLE assignments ADD COLUMN intent_revision bigint NOT NULL DEFAULT 1;
ALTER TABLE assignments ADD COLUMN suspend_revision bigint NOT NULL DEFAULT 0;
UPDATE assignments SET suspend_revision=intent_revision WHERE suspend_pending;
