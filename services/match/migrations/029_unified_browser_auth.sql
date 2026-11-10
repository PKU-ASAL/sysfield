ALTER TABLE users ADD COLUMN activated_at timestamptz DEFAULT now();
ALTER TABLE campaign_teams ADD COLUMN contact_email text NOT NULL DEFAULT '';
DO $$ DECLARE row record; uid uuid; BEGIN
 FOR row IN SELECT campaign_id,team_id,name FROM campaign_teams WHERE member_user_id IS NULL LOOP
  INSERT INTO users(name,role,status,activated_at) VALUES(row.name,'contestant','approved',NULL) RETURNING id INTO uid;
  UPDATE campaign_teams SET member_user_id=uid WHERE campaign_id=row.campaign_id AND team_id=row.team_id;
 END LOOP;
END $$;
DELETE FROM browser_sessions;
DELETE FROM team_sessions;
UPDATE team_tokens SET revoked_at=COALESCE(revoked_at,now());
UPDATE api_credentials SET revoked_at=COALESCE(revoked_at,now()) WHERE subject_kind='team';
ALTER TABLE browser_sessions DROP CONSTRAINT browser_sessions_auth_mode_check;
ALTER TABLE browser_sessions ADD CONSTRAINT browser_sessions_auth_mode_check CHECK(auth_mode IN ('oidc','local','password','team_token'));
ALTER TABLE browser_sessions ADD COLUMN scope_campaign_id text;
ALTER TABLE browser_sessions ADD COLUMN scope_team_id text;
ALTER TABLE browser_sessions ADD COLUMN source_credential text REFERENCES team_tokens(token_hash);
ALTER TABLE browser_sessions ADD CONSTRAINT session_scope_pair CHECK((scope_campaign_id IS NULL)=(scope_team_id IS NULL));
ALTER TABLE browser_sessions ADD CONSTRAINT session_scope_fk FOREIGN KEY(scope_campaign_id,scope_team_id) REFERENCES campaign_teams(campaign_id,team_id);
ALTER TABLE browser_sessions ADD CONSTRAINT team_login_scope CHECK((auth_mode='team_token')=(source_credential IS NOT NULL AND scope_campaign_id IS NOT NULL));
CREATE TABLE team_invitations (
 digest text PRIMARY KEY CHECK(digest ~ '^[0-9a-f]{64}$'),
 campaign_id text NOT NULL,
 team_id text NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 expires_at timestamptz NOT NULL,
 used_at timestamptz,
 revoked_at timestamptz,
 FOREIGN KEY(campaign_id,team_id) REFERENCES campaign_teams(campaign_id,team_id),
 CHECK(expires_at>created_at)
);
CREATE UNIQUE INDEX team_invitation_live ON team_invitations(campaign_id,team_id) WHERE used_at IS NULL AND revoked_at IS NULL;
CREATE TABLE team_creation_requests (
 campaign_id text NOT NULL REFERENCES campaigns(id),
 request_key text NOT NULL,
 request_digest text NOT NULL,
 team_id text NOT NULL,
 PRIMARY KEY(campaign_id,request_key),
 FOREIGN KEY(campaign_id,team_id) REFERENCES campaign_teams(campaign_id,team_id)
);
CREATE TABLE team_identity_events (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 campaign_id text NOT NULL,
 team_id text NOT NULL,
 action text NOT NULL,
 actor text NOT NULL,
 occurred_at timestamptz NOT NULL DEFAULT now(),
 FOREIGN KEY(campaign_id,team_id) REFERENCES campaign_teams(campaign_id,team_id)
);
ALTER TABLE api_credentials ADD COLUMN source_login_credential text REFERENCES team_tokens(token_hash);
CREATE INDEX api_credentials_source_login_idx ON api_credentials(source_login_credential) WHERE source_login_credential IS NOT NULL;
