-- Restrict uniqueness to collector-produced directory references.
CREATE UNIQUE INDEX observations_tetragon_directory_unique
ON observations (assignment_id, source, external_ref)
WHERE source = 'tetragon-jsonl';
