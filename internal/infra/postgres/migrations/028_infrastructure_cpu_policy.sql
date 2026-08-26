ALTER TABLE infrastructure_evidence
    ADD COLUMN physical_cpu bigint NOT NULL DEFAULT 0 CHECK (physical_cpu >= 0),
    ADD COLUMN cpu_overcommit_ratio bigint NOT NULL DEFAULT 1 CHECK (cpu_overcommit_ratio BETWEEN 1 AND 16);
