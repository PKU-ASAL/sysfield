-- Reusable team_tokens replaced one-use team_join_credentials. The old table
-- has no runtime readers; remove it after migration 020 copied active records.
DROP TABLE team_join_credentials;
