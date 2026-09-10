-- 006_assignment_subnets.sql
--
-- Docker 在同一宿主地址空间拒绝重叠 CIDR。一个 assignment 的 reset 会保留
-- 旧代用于取证，因此槽位按 (assignment, generation) 分配，而非按队伍或
-- assignment 哈希；released_at 只在 archive 已拆净所有代次后写入。
CREATE TABLE assignment_subnets (
    assignment_id TEXT NOT NULL REFERENCES assignments (id),
    generation    INTEGER NOT NULL CHECK (generation >= 0),
    subnet_index  INTEGER NOT NULL CHECK (subnet_index >= 0 AND subnet_index < 1024),
    allocated_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    released_at   TIMESTAMPTZ,
    PRIMARY KEY (assignment_id, generation)
);

-- NULL 表示该代 topology 仍可能占用 Docker 地址空间；整个控制面只能有一个
-- 活跃代次使用同一个槽位。已 archive 的历史行保留，槽位则可被未来比赛复用。
CREATE UNIQUE INDEX assignment_subnets_active_slot_idx
    ON assignment_subnets (subnet_index)
    WHERE released_at IS NULL;
