-- A 选手端操作凭据 may delegate one assignment-scoped flag credential when it
-- downloads that assignment's access package. The child must stop
-- authenticating when its parent is revoked, so revocation stays meaningful:
-- without this link, revoking the portal credential would leave flag
-- submission alive from an already-downloaded package until the environment
-- changed generation. Delegation is one level (portal -> assignment flag).
ALTER TABLE api_credentials
 ADD COLUMN parent_credential_id text REFERENCES api_credentials(id) ON DELETE SET NULL;

CREATE INDEX api_credentials_parent_credential
 ON api_credentials(parent_credential_id)
 WHERE parent_credential_id IS NOT NULL;