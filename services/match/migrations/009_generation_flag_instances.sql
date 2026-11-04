-- Clean test-state cutover: do not silently reinterpret deployed flags or replay
-- old admitted operations with a new derivation protocol.
DO $$ BEGIN
    IF EXISTS (SELECT 1 FROM canaries)
       OR EXISTS (SELECT 1 FROM assignment_runtime_operations WHERE intent = 'apply') THEN
        RAISE EXCEPTION 'generation flags require clean test state; retire old instances using their original binary before switching';
    END IF;
END $$;

CREATE TABLE flag_instances (
    assignment_id text NOT NULL REFERENCES assignments(id) ON DELETE CASCADE,
    generation integer NOT NULL CHECK (generation >= 0),
    objective_key text NOT NULL CHECK (objective_key <> ''),
    derivation_version text NOT NULL CHECK (derivation_version = 'generation-v1'),
    digest text NOT NULL CHECK (digest ~ '^[0-9a-f]{64}$'),
    PRIMARY KEY (assignment_id, generation, objective_key)
);
DROP TABLE canaries;
