-- When the worker holding an old generation cannot be reached, release of that generation can never be proved and
-- a reset waits forever. An administrator may acknowledge the residue: the reset continues with a new generation,
-- but the old one is still unreleased. Nothing here marks it released, clears its quarantine or frees its subnet
-- and lease addresses; those stay until the worker produces authoritative evidence. residue_resolved_at is set only
-- when that evidence arrives.
ALTER TABLE assignment_generations
 ADD COLUMN residue_acknowledged_by text,
 ADD COLUMN residue_acknowledged_at timestamptz,
 ADD COLUMN residue_reason text,
 ADD COLUMN residue_worker text,
 ADD COLUMN residue_probe text,
 ADD COLUMN residue_resolved_at timestamptz,
 ADD CONSTRAINT assignment_generations_residue_complete CHECK (
   (residue_acknowledged_at IS NULL) = (residue_acknowledged_by IS NULL)
   AND (residue_acknowledged_at IS NULL) = (residue_worker IS NULL)
   AND (residue_resolved_at IS NULL OR residue_acknowledged_at IS NOT NULL));
