-- An administrator may say where the next generation of an assignment goes when
-- they reset it: require one worker, or avoid one. The hint is stored on the
-- request when it is admitted, copied onto the new generation in the same
-- transaction that creates it, and read once, when that generation's topology
-- is placed. The placement record stays the only authority afterwards.
--
-- A reset that carries a hint is an administrator moving an environment, not a
-- team spending its own resets, so it does not count against the team's quota
-- or cooldown.
ALTER TABLE reset_requests
 ADD COLUMN placement_mode text CHECK (placement_mode IN ('require','avoid')),
 ADD COLUMN placement_worker text,
 ADD CONSTRAINT reset_requests_placement_pair CHECK ((placement_mode IS NULL) = (placement_worker IS NULL)),
 ADD COLUMN quota_exempt boolean NOT NULL DEFAULT false;
ALTER TABLE assignment_generations
 ADD COLUMN placement_mode text CHECK (placement_mode IN ('require','avoid')),
 ADD COLUMN placement_worker text,
 ADD CONSTRAINT assignment_generations_placement_pair CHECK ((placement_mode IS NULL) = (placement_worker IS NULL));
