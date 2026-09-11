-- 007_campaign_max_teams.sql
-- 队伍动态化：build 时不再冻结 roster，而是给比赛设一个队伍上限，队伍在 build
-- 之后动态添加。max_teams = 0 表示不限。
ALTER TABLE campaigns ADD COLUMN max_teams INTEGER NOT NULL DEFAULT 0;
