-- A previous cleanup marker only covered topology/subnet teardown. Reopen
-- archived assignments that still retain a live lease or generated package so
-- the reconciler can finish the access cleanup before reporting complete.
UPDATE assignment_cleanup ac
SET state = 'pending', completed_at = NULL
WHERE ac.state = 'complete'
  AND EXISTS (
      SELECT 1 FROM assignments a
      LEFT JOIN access_leases l ON l.assignment_id = a.id AND l.revoked_at IS NULL
      LEFT JOIN provisioned_packages p ON p.assignment_id = a.id
      WHERE a.id = ac.assignment_id AND (l.assignment_id IS NOT NULL OR p.assignment_id IS NOT NULL)
  );
