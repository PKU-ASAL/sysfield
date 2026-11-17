-- Each execution host runs its own Sysbox, so the control plane decides and
-- records where a topology runs. The row is written before the first apply is
-- sent and is never changed: retries, observation, release and cleanup of that
-- topology all go to the same worker.
CREATE TABLE runtime_placements (
    topology      TEXT PRIMARY KEY,
    assignment_id TEXT NOT NULL REFERENCES assignments(id),
    worker        TEXT NOT NULL CHECK (worker <> ''),
    placed_at     TIMESTAMPTZ NOT NULL DEFAULT clock_timestamp()
);

CREATE INDEX runtime_placements_assignment_idx ON runtime_placements (assignment_id, placed_at DESC);
CREATE INDEX runtime_placements_worker_idx ON runtime_placements (worker);
