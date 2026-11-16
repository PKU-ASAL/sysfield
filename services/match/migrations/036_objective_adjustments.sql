ALTER TABLE bscore_commands ADD COLUMN objective_key text NOT NULL DEFAULT '';
ALTER TABLE bscore_commands DROP CONSTRAINT bscore_commands_progress_root_version_key;
CREATE UNIQUE INDEX bscore_commands_target_version ON bscore_commands(progress_root,objective_key,version);

CREATE TABLE bscore_objective_adjustments (
 progress_root text NOT NULL REFERENCES bscore_targets(progress_root),
 objective_key text NOT NULL,
 bps integer NOT NULL DEFAULT 0 CHECK(bps BETWEEN 0 AND 10000),
 use_environment_default boolean NOT NULL DEFAULT true,
 accepted_version bigint NOT NULL DEFAULT 0 CHECK(accepted_version >= 0),
 applied_version bigint NOT NULL DEFAULT 0 CHECK(applied_version >= 0),
 applied_bps integer NOT NULL DEFAULT 0 CHECK(applied_bps BETWEEN 0 AND 10000),
 dirty boolean NOT NULL DEFAULT true,
 PRIMARY KEY(progress_root,objective_key)
);
CREATE INDEX bscore_objective_queue ON bscore_objective_adjustments(dirty,progress_root,objective_key);
