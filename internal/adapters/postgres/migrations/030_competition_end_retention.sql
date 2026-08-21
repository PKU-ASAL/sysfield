UPDATE competitions
SET retain_until = ended_at + interval '90 days'
WHERE state = 'ended'
  AND ended_at IS NOT NULL
  AND retain_until IS NULL;
