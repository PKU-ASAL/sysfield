CREATE TABLE flag_submissions (
 id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
 occurred_at timestamptz NOT NULL DEFAULT now(),
 campaign_id text NOT NULL REFERENCES campaigns(id),
 team_id text NOT NULL,
 subject_id text NOT NULL,
 credential_id text NOT NULL DEFAULT '',
 auth_method text NOT NULL DEFAULT '',
 source_login_id text NOT NULL DEFAULT '',
 assignment_id text NOT NULL,
 match_id text NOT NULL DEFAULT '',
 generation integer,
 objective_key text NOT NULL DEFAULT '',
 input_digest text NOT NULL CHECK(input_digest ~ '^[0-9a-f]{64}$'),
 digest_version text NOT NULL DEFAULT 'hmac-sha256-v1',
 result text NOT NULL CHECK(result IN ('correct','already_solved','incorrect','denied','closed','locked')),
 score_delta integer NOT NULL DEFAULT 0,
 foreign_team_id text NOT NULL DEFAULT '',
 FOREIGN KEY(campaign_id,team_id) REFERENCES campaign_teams(campaign_id,team_id)
);
CREATE INDEX flag_submissions_campaign_page ON flag_submissions(campaign_id,occurred_at DESC,id DESC);
CREATE INDEX flag_submissions_team_page ON flag_submissions(campaign_id,team_id,occurred_at DESC,id DESC);
CREATE INDEX flag_submissions_assignment ON flag_submissions(assignment_id,occurred_at DESC);
CREATE INDEX flag_instances_digest_lookup ON flag_instances(digest);
