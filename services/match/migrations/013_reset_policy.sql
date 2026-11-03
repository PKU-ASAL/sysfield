ALTER TABLE campaigns ADD COLUMN reset_max integer NOT NULL DEFAULT 0 CHECK (reset_max >= 0), ADD COLUMN reset_cooldown_seconds integer NOT NULL DEFAULT 0 CHECK (reset_cooldown_seconds >= 0);
