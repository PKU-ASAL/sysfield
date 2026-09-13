-- 008_team_tokens.sql
-- team_token 平台内部化：submit 记分要用 CTFd 的 captain token 和 flag→challenge
-- 映射，但 agent 不该持有它们（docs/design 三要素模型：agent 只持 contestant_token）。
-- access 时落库，submit 时读。
CREATE TABLE team_tokens (
    assignment_id TEXT PRIMARY KEY,
    team_token    TEXT NOT NULL,
    challenges    JSONB NOT NULL
);
