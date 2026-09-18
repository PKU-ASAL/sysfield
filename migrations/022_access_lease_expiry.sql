-- Make WireGuard lease expiry and data-plane cleanup explicit.
ALTER TABLE access_leases ADD COLUMN expires_at TIMESTAMPTZ;
ALTER TABLE access_leases ADD COLUMN deregistered_at TIMESTAMPTZ;

UPDATE access_leases l
SET expires_at = c.window_close_at
FROM assignments a
JOIN campaigns c ON c.id = a.campaign_id
WHERE l.assignment_id = a.id AND l.expires_at IS NULL;

ALTER TABLE access_leases ALTER COLUMN expires_at SET NOT NULL;
CREATE INDEX access_leases_expiry_idx ON access_leases(expires_at) WHERE revoked_at IS NULL;
