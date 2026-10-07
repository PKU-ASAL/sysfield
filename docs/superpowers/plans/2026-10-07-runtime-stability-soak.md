# Runtime Stability Soak Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development or executing-plans to implement this plan task-by-task.

**Goal:** Add a guarded 10-team, 30-minute isolated runtime soak that records durable-operation, database-lock and resource-leak evidence without touching production.

**Architecture:** The soak runs only inside an explicitly supplied isolated Docker daemon/runner. It drives the existing CyberField API and Sysbox durable executor, samples bounded aggregate telemetry, injects controlled controller/API restarts, and retains evidence on cleanup failure. It does not claim production capacity from a constrained runner.

**Tech Stack:** Python pytest harness, Docker/Compose, PostgreSQL aggregate queries, Prometheus text endpoints, JSON evidence.

## Global Constraints

- Never use the production Docker socket or `cfwg0`.
- Require explicit isolated daemon and verified CyberField/Sysbox images.
- Never delete a stack or database when authoritative cleanup is unconfirmed.
- No per-team secrets or raw inputs in evidence.
- Run 10 teams, 3 lifecycle cycles, 30 minutes with 4 workers; existing 1/2/4 samples remain a separate baseline.

## Tasks

- [ ] Add a preflight that proves Docker daemon identity, private netns, project ownership and resource limits.
- [ ] Add a fixed 10-team fixture with activate/provision/switch/reset/archive cycles and one bounded slow-node gate.
- [ ] Add aggregate samplers for journal counts/oldest age, PostgreSQL waits/locks, active leases/packages/subnets, container count, RSS/CPU/FD and disk usage.
- [ ] Add controlled restart points for controller, Sysbox API and agent; record exact phase and operation identities.
- [ ] Add fail-closed cleanup and evidence manifest; retain the runner state on any unresolved operation.
- [ ] Add unit tests with failure-first cleanup and sampler fixtures.
- [ ] Run focused tests, then the isolated 10-team 30-minute soak and publish redacted evidence.
