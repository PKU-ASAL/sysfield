CREATE TABLE local_user_credentials (
    user_id uuid PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    username text NOT NULL UNIQUE,
    password_hash text NOT NULL
);
CREATE TABLE registration_invitations (
    digest text PRIMARY KEY,
    issued_by uuid NOT NULL REFERENCES users(id),
    issued_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    redeemed_by uuid UNIQUE REFERENCES users(id),
    redeemed_at timestamptz,
    CHECK ((redeemed_by IS NULL) = (redeemed_at IS NULL))
);
CREATE TABLE account_registration_events (
    user_id uuid PRIMARY KEY REFERENCES users(id),
    source text NOT NULL CHECK (source IN ('password','oidc')),
    status text NOT NULL CHECK (status IN ('pending','approved')),
    invitation_digest text REFERENCES registration_invitations(digest),
    occurred_at timestamptz NOT NULL DEFAULT now()
);
ALTER TABLE browser_sessions DROP CONSTRAINT browser_sessions_auth_mode_check;
ALTER TABLE browser_sessions ADD CONSTRAINT browser_sessions_auth_mode_check
    CHECK (auth_mode IN ('oidc','local','password'));
