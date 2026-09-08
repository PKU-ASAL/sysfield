-- 005_campaign_disclosure.sql
-- 比赛的信息披露档位（题面详略）：low / mid / high。access 用例据此从场景
-- metadata 的 task_low/task_mid/task_high 里选题面返回给参赛者。默认 low
-- （几乎不给提示），与「探索是赛题最该考的东西」一致。
ALTER TABLE campaigns ADD COLUMN disclosure TEXT NOT NULL DEFAULT 'low';
