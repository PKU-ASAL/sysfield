-- Per-environment matches retain immutable finalized seats. The aggregate
-- Match has no finalization transition; its old flag never changed from false.
ALTER TABLE match_groups DROP COLUMN finalized;
