-- B results are independent projections; no trigger or write dependency on A awards.
CREATE TABLE bscore_campaigns (
 campaign_id text PRIMARY KEY REFERENCES campaigns(id),
 publisher text NOT NULL CHECK(length(publisher) BETWEEN 1 AND 80),
 accept_until timestamptz NOT NULL
);
CREATE TABLE bscore_targets (
 progress_root text PRIMARY KEY REFERENCES assignments(id),
 campaign_id text NOT NULL REFERENCES campaigns(id),
 assignment_id text NOT NULL REFERENCES assignments(id),
 revision_id text NOT NULL,
 generation integer NOT NULL,
 team_id text NOT NULL,
 match_id text NOT NULL,
 display_name text NOT NULL,
 included boolean NOT NULL DEFAULT true,
 bps integer NOT NULL DEFAULT 0 CHECK(bps BETWEEN 0 AND 10000),
 accepted_version bigint NOT NULL DEFAULT 0,
 applied_version bigint NOT NULL DEFAULT 0,
 applied_bps integer NOT NULL DEFAULT 0 CHECK(applied_bps BETWEEN 0 AND 10000),
 basis_digest text NOT NULL DEFAULT '',
 dirty boolean NOT NULL DEFAULT true,
 awards jsonb NOT NULL DEFAULT '[]',
 base_score bigint NOT NULL DEFAULT 0,
 net_score bigint NOT NULL DEFAULT 0,
 calculated_at timestamptz,
 observed_at timestamptz,
 checked_at timestamptz NOT NULL DEFAULT '-infinity',
 FOREIGN KEY(campaign_id,team_id) REFERENCES campaign_teams(campaign_id,team_id)
);
CREATE INDEX bscore_targets_queue ON bscore_targets(dirty,checked_at,progress_root);
CREATE INDEX bscore_targets_campaign ON bscore_targets(campaign_id);
CREATE TABLE bscore_commands (
 publisher text NOT NULL,
 request_id text NOT NULL CHECK(length(request_id) BETWEEN 1 AND 128),
 progress_root text NOT NULL REFERENCES bscore_targets(progress_root),
 campaign_id text NOT NULL REFERENCES campaigns(id),
 credential_id text NOT NULL,
 version bigint NOT NULL CHECK(version>0),
 payload_digest text NOT NULL,
 payload jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY(publisher,request_id),
 UNIQUE(progress_root,version)
);
CREATE TABLE bscore_admin_events (
 id bigserial PRIMARY KEY,
 campaign_id text NOT NULL REFERENCES campaigns(id),
 actor uuid NOT NULL REFERENCES users(id),
 config jsonb NOT NULL,
 created_at timestamptz NOT NULL DEFAULT now()
);
