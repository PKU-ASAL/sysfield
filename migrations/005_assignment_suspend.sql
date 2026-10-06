-- Teardown can outlive a cancelled controller request. Reactivation must finish
-- the previous teardown before applying the same topology generation again.
ALTER TABLE assignments ADD COLUMN suspend_pending boolean NOT NULL DEFAULT false;
-- Existing inactive environments may already have an unfinished destroy run.
UPDATE assignments SET suspend_pending=true WHERE NOT active;
-- Repair revocation intents missed by the previous best-effort switch path.
-- Addresses remain reserved until the data plane confirms deregistration.
UPDATE access_leases SET revoked_at=COALESCE(revoked_at,now())
WHERE deregistered_at IS NULL
  AND assignment_id IN (SELECT id FROM assignments WHERE NOT active);
DELETE FROM provisioned_packages
WHERE assignment_id IN (SELECT id FROM assignments WHERE NOT active);
