-- 015_remove_legacy_team_tokens.sql
-- CTFd captain tokens are retired; remove the unused compatibility table.
DROP TABLE IF EXISTS team_tokens;
