-- 统一认证（UAAA OAuth）与准入控制的数据模型。
--
-- users：用户档案 + 角色。profile 存 UAAA userinfo 返回的完整 dict（原始、可扩展），
--   student_id / name / email 是从 profile 按配置 key 提取出来的常用字段（冗余，便于查询）。
-- campaign_teams.student_id：队伍绑定的学号，是「受邀/参赛过」白名单的唯一派生源。
-- campaigns.access_code_hash：比赛准入码的 sha256（4 单词码，明文只在生成时给管理员看一次）。
CREATE TABLE users (
    student_id    TEXT PRIMARY KEY,
    name          TEXT,
    email         TEXT,
    role          TEXT NOT NULL DEFAULT 'contestant'
        CHECK (role IN ('contestant', 'admin', 'super_admin')),
    profile       JSONB,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_login_at TIMESTAMPTZ
);

ALTER TABLE campaign_teams ADD COLUMN student_id TEXT;
CREATE INDEX campaign_teams_student_idx ON campaign_teams (student_id);

ALTER TABLE campaigns ADD COLUMN access_code_hash TEXT;
