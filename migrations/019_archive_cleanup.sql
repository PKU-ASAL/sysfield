-- Cleanup is independent from the historical assignment outcome. A ready or
-- failed assignment may still have runtime resources to release after archive.
CREATE TABLE assignment_cleanup (
    assignment_id TEXT PRIMARY KEY REFERENCES assignments(id) ON DELETE CASCADE,
    state TEXT NOT NULL DEFAULT 'pending'
        CHECK (state IN ('pending', 'complete')),
    completed_at TIMESTAMPTZ
);

-- Existing archived campaigns enter the same reconciler-driven cleanup path.
INSERT INTO assignment_cleanup (assignment_id, state)
SELECT a.id, CASE WHEN a.outcome = 'destroyed' THEN 'complete' ELSE 'pending' END
FROM assignments a
JOIN campaigns c ON c.id = a.campaign_id
WHERE c.state = 'archived'
ON CONFLICT (assignment_id) DO NOTHING;
