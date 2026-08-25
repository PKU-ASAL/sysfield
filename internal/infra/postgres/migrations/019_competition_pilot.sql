CREATE TABLE IF NOT EXISTS competitions (
    id text PRIMARY KEY,
    name text NOT NULL,
    state text NOT NULL,
    version bigint NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    frozen_at timestamptz,
    opened_at timestamptz,
    ended_at timestamptz,
    retain_until timestamptz
);

CREATE TABLE IF NOT EXISTS competition_teams (
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
    team_id text NOT NULL REFERENCES teams(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (competition_id, team_id)
);

CREATE TABLE IF NOT EXISTS competition_challenges (
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
    challenge_id text NOT NULL REFERENCES challenges(id) ON DELETE RESTRICT,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (competition_id, challenge_id)
);

CREATE TABLE IF NOT EXISTS preflight_reports (
    id text PRIMARY KEY,
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
	 frozen_version bigint NOT NULL,
    passed boolean NOT NULL,
    checks jsonb NOT NULL,
	 created_at timestamptz NOT NULL,
	 UNIQUE (id, competition_id, frozen_version)
);

CREATE TABLE IF NOT EXISTS preparations (
    id text PRIMARY KEY,
    competition_id text NOT NULL REFERENCES competitions(id) ON DELETE CASCADE,
    frozen_version bigint NOT NULL,
    preflight_id text NOT NULL,
    state text NOT NULL,
    expected_items integer NOT NULL,
    version bigint NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
	 UNIQUE (competition_id, frozen_version),
	 FOREIGN KEY (preflight_id, competition_id, frozen_version)
	     REFERENCES preflight_reports(id, competition_id, frozen_version) ON DELETE RESTRICT
);

CREATE TABLE IF NOT EXISTS preparation_items (
    id text PRIMARY KEY,
    preparation_id text NOT NULL REFERENCES preparations(id) ON DELETE CASCADE,
    team_id text NOT NULL,
    challenge_id text NOT NULL,
    sandbox_id text,
    sandbox_generation bigint,
    stage text NOT NULL,
    failure_class text,
    failure_message text,
    attempt integer NOT NULL DEFAULT 0,
    version bigint NOT NULL,
    created_at timestamptz NOT NULL,
    updated_at timestamptz NOT NULL,
    UNIQUE (preparation_id, team_id, challenge_id)
);

CREATE TABLE IF NOT EXISTS preparation_attempts (
	 id text PRIMARY KEY,
	 preparation_item_id text NOT NULL REFERENCES preparation_items(id) ON DELETE CASCADE,
	 attempt integer NOT NULL CHECK (attempt > 0),
	 sandbox_id text NOT NULL REFERENCES sandboxes(id) ON DELETE RESTRICT,
	 sandbox_generation bigint NOT NULL CHECK (sandbox_generation > 0),
	 state text NOT NULL,
	 created_at timestamptz NOT NULL,
	 retired_at timestamptz,
	 UNIQUE (preparation_item_id, attempt),
	 UNIQUE (sandbox_id, sandbox_generation)
);

CREATE TABLE IF NOT EXISTS canary_assignments (
    id text PRIMARY KEY,
    assignment_id text NOT NULL UNIQUE REFERENCES assignments(id) ON DELETE CASCADE,
    sandbox_id text NOT NULL,
    generation bigint NOT NULL,
    instance_id text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS submissions (
    id text PRIMARY KEY,
    assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    team_id text NOT NULL,
    challenge_id text NOT NULL,
    canary_id text NOT NULL,
    state text NOT NULL,
    idempotency_key text NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (assignment_id, idempotency_key)
);

CREATE TABLE IF NOT EXISTS competition_commands (
    subject_type text NOT NULL,
    subject_id text NOT NULL,
    idempotency_key text NOT NULL,
    result jsonb NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (subject_type, subject_id, idempotency_key)
);

ALTER TABLE assignments ADD COLUMN IF NOT EXISTS competition_id text REFERENCES competitions(id) ON DELETE RESTRICT;
ALTER TABLE assignments ADD COLUMN IF NOT EXISTS preparation_id text REFERENCES preparations(id) ON DELETE RESTRICT;
ALTER TABLE assignments ADD COLUMN IF NOT EXISTS sandbox_generation bigint;
ALTER TABLE assignments ADD COLUMN IF NOT EXISTS version bigint NOT NULL DEFAULT 1;
ALTER TABLE assignments DROP CONSTRAINT IF EXISTS assignments_team_id_challenge_id_key;
CREATE UNIQUE INDEX IF NOT EXISTS assignments_competition_team_challenge ON assignments(competition_id, team_id, challenge_id) WHERE competition_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS assignments_selected_sandbox ON assignments(sandbox_id);
