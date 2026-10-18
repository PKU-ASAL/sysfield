-- Match groups are the aggregate boundary for one team's multi-scenario run.
-- Existing matches/assignments remain intact during the transition; new code
-- may link several assignment environments to one group without rewriting
-- historical scoring or observation identities.
CREATE TABLE match_groups (
    id text PRIMARY KEY,
    campaign_id text NOT NULL REFERENCES campaigns(id),
    red_team_id text NOT NULL,
    blue_team_id text,
    finalized boolean NOT NULL DEFAULT false,
    max_active_environments integer NOT NULL DEFAULT 1,
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    CONSTRAINT match_groups_max_active_check CHECK (max_active_environments >= 1),
    CONSTRAINT match_groups_red_blue_distinct CHECK (blue_team_id IS NULL OR blue_team_id <> red_team_id),
    FOREIGN KEY (campaign_id, red_team_id) REFERENCES campaign_teams(campaign_id, team_id),
    FOREIGN KEY (campaign_id, blue_team_id) REFERENCES campaign_teams(campaign_id, team_id),
    UNIQUE (campaign_id, red_team_id),
    UNIQUE (id, campaign_id)
);

CREATE TABLE match_group_environments (
    match_group_id text NOT NULL REFERENCES match_groups(id) ON DELETE CASCADE,
    campaign_id text NOT NULL,
    assignment_id text NOT NULL UNIQUE REFERENCES assignments(id) ON DELETE CASCADE,
    scenario_revision_id text NOT NULL,
    ordinal integer NOT NULL,
    created_at timestamp with time zone NOT NULL DEFAULT now(),
    PRIMARY KEY (match_group_id, assignment_id),
    FOREIGN KEY (match_group_id, campaign_id)
        REFERENCES match_groups(id, campaign_id)
        ON DELETE CASCADE,
    FOREIGN KEY (campaign_id, scenario_revision_id)
        REFERENCES campaign_scenarios(campaign_id, revision_id)
        DEFERRABLE INITIALLY DEFERRED,
    CONSTRAINT match_group_environment_ordinal_check CHECK (ordinal >= 0)
);

CREATE INDEX match_group_environments_assignment_idx
    ON match_group_environments (assignment_id);

CREATE INDEX match_groups_campaign_idx
    ON match_groups (campaign_id, red_team_id);
