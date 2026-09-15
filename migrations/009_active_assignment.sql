-- 活跃题目：每队同时最多 max_active_per_team 道题活跃（环境常驻、可接入），
-- 其余休眠（环境释放、接入撤销）。active 是可逆的——休眠不等同于 archive 的
-- destroyed，重新激活会重新 apply。
ALTER TABLE assignments ADD COLUMN active BOOLEAN NOT NULL DEFAULT TRUE;

ALTER TABLE campaigns ADD COLUMN max_active_per_team INTEGER NOT NULL DEFAULT 1
    CHECK (max_active_per_team >= 1);
