# Competition modes, cross-team reset and VM observation implementation plan

> **For agentic workers:** implement task-by-task with independent branches/worktrees. Every task requires focused tests before merge and preserves the existing single-writer archive and durable runtime journal.

**Goal:** Evolve CyberField from team-owned assignments into explicit offensive/adversarial matches with red/blue seats, correct cross-team scoring, safe reset/history behavior, and a verified one-VM SysArmor observation path.

**Architecture:** Campaign owns frozen mode and rules. Match owns a red seat, an optional read-only blue seat in offensive mode, a required blue seat in adversarial mode, and one shared Assignment. RuntimeGeneration remains an assignment concern. Observation sources (Tetragon or SysArmor) submit to one canonical archive commit boundary; query/export authorization selects Match, seat and generation.

**Tech Stack:** Go modular monolith, PostgreSQL append-only migrations, existing authorization and coordination ports, gateway/OpenAPI, React/Vite, Sysbox/Firecracker, SysArmor DataBatch/DataAck.

## 阶段状态与执行顺序（2026-10-09 审查修订）

本计划是 2026-10-09 的历史阶段基线，勾选状态不再用于判断当前功能是否已实现。当前比赛模型和 E2E 状态以架构、运行指南及实际验收为准。原始现状审查见
[实施前架构审查](../../design/2026-10-09-competition-implementation-review.md)。
用户已授权按已讨论原则推进；首版逐 generation 轮换 flag，仅接受当前代；reset 不重新发分。
下面的顺序优先于后文原始 Task 编号；编号保留以便追踪。

| 顺序 / PR 边界 | 对应任务与交付 | 依赖、完成门槛 |
| --- | --- | --- |
| P0 设计与审查 | 本文、模型文档、代码风险清单 | 已完成源码核验与定向测试；业务功能尚未修改 |
| P1 统一领域模型 | Task 1；Mode/Match/Seat/FlagInstance 纯规则 | 同代身份稳定、逐代 flag 轮换；非法席位组合拒绝；不开放新模式 |
| P2 持久关系与配置 | Task 2；追加迁移、新模型初始化、报名/配对定稿 | 一 Assignment 一 Match，复用 campaign_teams；空库初始化及废弃结构退出验证 |
| P3 共享运行身份与协调 | 新增 Task 2A；活动槽、共享激活、稳定 topology、撤销 | 两参与队伍不能抢占同一活动槽；archive/reset/activate 无死锁和旧代复活 |
| P4 席位权限、评分与接入 | Task 3、4，拆权限/评分/凭据 PR | 依赖 P2/P3；所有授权入口一致、一次发分、红蓝 package 隔离后才启用新模式 |
| P5 历史代次观测 | Task 6A；可信目录、蓝队查询导出、前端 | 依赖 P4；reset 后旧游标仍绑定旧代，逐块鉴权；缺失历史不伪造 |
| P6 持久 reset | Task 5；申请审批、幂等、fence、清理和恢复 | 依赖 P3/P4/P5；故障点逐一恢复验证；分数/历史证据不变 |
| P7 最小 writeup | Task 6B；私有、有界、版本化交付 | 依赖 P4，可与 P5/P6 分开推进；不引入蓝队自动判分 |
| V0/V1 VM 核实 | Task 7；只读制品审计、隔离 VM 本地采集 | 可独立于 P1–P7；真实制品和 SysArmor 证据齐全才进入 receiver 实现 |
| V2 VM 交付 | Task 8；来源身份、持久 ACK、唯一 writer | 依赖 V1/P3/P5；同包复用不等于单 writer，先审核实际写入进程边界 |
| P8 联合切换 | Task 9；真实 DB/浏览器/Docker/VM/恢复演练 | 每条启用功能均有证据；删除迁移期旧授权分支、无旧执行器 fallback |

### 每个 PR 的交付规则

- 独立分支；同一迁移序号、OpenAPI、授权合同和协调器各有单一修改负责人。
- 后文 009/010/011 是规划时的示意序号；新 migration 按实际合并顺序分配，历史代次先于 reset，不能插入或重排已发布 migration。
- 依赖 PR 先合并，再更新消费者；可并行准备独立工作，不并行运行宿主数据面 E2E。
- 标明 schema 合并、代码可用和测试栈切换三种状态，不能把空表/未接线 helper 当作功能交付。
- 先失败用例，再实现；涉及锁与资源状态运行 race 和真实 PostgreSQL 交错测试。
- 每个阶段更新架构、API、运维及适用的 AGENTS.md 条款；修改已发布 SQL/checksum 禁止。
- 回退使用对应版本的完整隔离快照或重建测试栈，不引入旧二进制读取新 schema 的兼容层。

## 清洁重构约束（优先于早期迁移假设）

当前没有生产比赛。不建设旧比赛回填、旧 flag 派生兼容、双写、旧授权 fallback 或旧 API 别名。
默认使用新数据库和独立测试栈；赛题 bundle / Sysbox revision 合同保留。旧运行实例用原版
完成资源清理后退出，不迁移未完成 journal。未识别或仍使用的实例不属于自动清理范围。
已发布 migration/checksum 保持不变，追加 migration 删除不再使用的结构。
每个行为 PR 列出替代并删除的旧字段/方法/路由/配置/测试；最终没有旧业务执行入口。
新协议内前代资源恢复、历史日志和 award 保留属于必要业务能力，不属于旧实现兼容。

## Global Constraints

- Keep `internal/core` pure and `internal/app` adapter-free.
- Do not put red-team authorization behind `EnvironmentRead`.
- Do not include runtime generation in the stable score-award uniqueness key.
- Reset never clears awards, extends campaign time or deletes committed evidence.
- A complete export checkpoint confirms one chunk; `complete=true` confirms the snapshot.
- Only one canonical archive writer exists; VM ingestion must use that commit interface.
- Unknown VM/identity/telemetry status is not treated as zero events.
- Migrations are append-only; no production or active-QEMU destructive tests.

## Review baseline and risks

The current code derives assignments from `(campaign, team, scenario revision)` and stores `assignments.team_id`; HTTP authorization and flag scoring assume that team owns the environment. `score_awards` is unique on `(assignment_id, scoring_key)` and the award recipient is read from `assignments.team_id`. Reset advances generation, revokes access before the CAS, and has no durable reset-request/audit entity. Historical observation references exist, but stream/export derive only the current generation. The current Docker source is verified and published; actual L3 VM SysArmor installation and enrollment remain unverified.

The migration risk is high in authorization and scoring: relaxing same-team checks without moving award ownership permits wrong-team awards and leaked telemetry. Resource reset and observation retention must be coordinated by stable Match/Assignment identity plus generation selection. Any VM implementation that trusts guest topology labels or opens a second archive writer violates current boundaries.

### Task 1: Freeze the unified domain and generation-bound flag rules

**Files:**
- Create: `docs/design/2026-10-09-competition-modes-and-observation.md` (already drafted; update only through review)
- Create: `docs/operations/evidence/2026-10-09-model-baseline.json`
- Test: `internal/core/campaign/*_test.go`

- [x] Record `offensive`, `adversarial`, `match`, `match_seat`, `assignment`, `generation`, `objective`, `flag_instance`, `reset_request`, `writeup` definitions.
- [ ] Define new Match/Seat/Assignment creation and generation-bound FlagInstance rules directly. Use fresh fixtures; do not implement old assignment backfill helpers.
- [ ] Add pure validation tests: adversarial requires exactly one red and one blue seat; offensive permits zero or one blue read-only seat; seat teams differ; committed campaign mode changes and mutation of finalized pairings are rejected. New enrollment creates a new validated pairing without editing an existing one.
- [ ] Commit documentation and pure core domain rules only.

### Task 1 implementation checkpoint

Implemented in `internal/core/campaign/match.go` and `internal/core/canary/instance.go`:
mode vocabulary, finalized pairing validation, same-campaign distinct seats, and digest-only
FlagInstance identity with current-generation selection. Pure tests cover illegal combinations,
immutable finalized pairings, mode freeze and rejection of old/future/foreign instances.

The first PR delivered only domain rules. The subsequent generation-flag PR replaces
`DeriveValue` with its generation-aware signature, removes `CanaryCommit` and the `canaries`
table, persists `flag_instances`, rotates on reset/rebuild, and restricts submission/admin
lookup to the current generation. Apply recovery derives inputs from its journal generation.
The cutover migration refuses old flag/Apply state instead of backfilling or silently changing
admitted payloads. Match persistence and seat-based authorization remain separate pending work.

### Task 2: Add Match and seat persistence

**Files:**
- Create: `migrations/010_matches_and_seats.sql`
- Modify: `internal/core/campaign/` models and invariants
- Modify: `internal/app/buildcampaign/` ports and assembly
- Modify: `internal/adapter/postgres/` repositories and integration fixtures
- Test: disposable PostgreSQL migration, uniqueness and concurrent seat assignment tests

- [ ] Add campaign mode, campaign/match relation, one assignment per match, red/blue seat role, seat status and immutable committed fields.
- [ ] Reuse campaign_teams as participation; add foreign keys to campaign participation/team membership and unique constraints for one role per match and one seat per team per match.
- [ ] Add FlagInstance identity `(assignment_id, generation, objective_key)`, digest and derivation version in an append-only migration. All newly created generations use the new derivation. Do not implement the old derivation or a legacy execution selector.
- [ ] Build fresh offensive/adversarial fixtures through the new creation use cases. Remove obsolete team-owned relations and canary schema once their callers move; no production-data backfill is required.
- [ ] Preserve the existing subnet-allocation and lifecycle lock order; extend all participating writes together. Pairing locks campaign then participant rows sorted by team ID, then match/assignment rows in stable order. Operations that need the subnet lock acquire it before lifecycle row locks, as current resource transactions do. Add deadlock, concurrent pairing and frozen-mode tests.

### Task 2 first persistence slice

Implemented: migration 010, `internal/app/matches/ports.go`, PostgreSQL Match/Seat storage,
and administrator `GET /v1/campaigns/{campaign_id}/matches`. Existing Build/AddTeam transactions
now create one finalized red-only offensive Match per new Assignment. Enrollment capacity
is checked under the campaign row lock; the obsolete application-side count snapshot is removed.
Seat role/team uniqueness, same-campaign foreign keys, required seats, finalization and immutability
are enforced in PostgreSQL. Migration rejects nonempty assignment state rather than backfilling.

This is not completion of Task 2: blue/adversarial enrollment and the mode selection API are not
exposed yet. Existing `assignments.team_id` still serves the current runtime; Task 2A/3/4 must
replace that projection across coordination, access and scoring before shared matches are enabled.
No alternative executor, legacy mode switch or dual-write authorization path was introduced.
PR #75 separately changes access placement and assembly; reconcile its contracts in Task 2A/3.

### Task 2A: Shared runtime identity and coordination

**Files:**
- Modify: `internal/core/campaign/assignment.go`, `internal/app/coordination/resources.go`, `internal/app/coordination/assignments.go`
- Modify: `internal/app/activate/service.go`, `internal/adapter/postgres/activation_store.go`, `internal/adapter/postgres/lifecycle_locks.go`
- Modify: `internal/adapter/postgres/observations.go`, assignment/runtime readers and their focused tests

- [ ] Define one immutable runtime naming identity distinct from seat ownership for new assignments. Under the new model, repeat/recovered operations must preserve their original keys and payloads; do not carry active old-model operations across the cutover.
- [ ] Extend the existing coordinator to admit a sorted set of participant scopes atomically, preserving campaign exclusivity, fairness, cancellation cleanup and non-reentrancy. Do not acquire one participant lock inside another.
- [ ] Protect both participants' active slots transactionally. Offensive red may switch the shared target subject to policy; the read-only blue view selection cannot activate/suspend resources. Adversarial shared transitions are administrator-controlled initially.
- [ ] Test two matches sharing a participant, concurrent red/blue requests, campaign archive versus activation, reset versus access issuance, and interrupted suspension before reactivation.
- [ ] Prove new-model historical archive references resolve to unchanged topology identity and that new seat changes cannot redirect journal execution. Do not enable cross-team access until Task 3/4 are both complete.

### Task 2A coordination checkpoint

Runtime coordination now reads finalized Match seats into immutable participant sets;
`RunTeam`/`TeamScope` are replaced by `RunParticipants`/`ParticipantScope`. The dispatcher
keeps overlapping sets waiting outside worker slots, and the DB lifecycle/ownership locks
cover every participant in stable order. Missing Match scope rejects work instead of using
team-owned fallback. Switching owns campaign scope once (inner revocation only), and SQL
uses NO KEY UPDATE to preserve token FK lock compatibility. Offensive switches follow red
seats and reject occupied slots for either role; adversarial self-switch is not permitted.

Still pending before shared-mode enablement: new Match creation with optional blue,
seat authorization, red-seat award ownership, separate access/package identity and stable
runtime naming independent of assignments.team_id. This checkpoint is infrastructure;
it is not a playable adversarial release or completion of the full P3/P4 work.

### Task 3: Introduce cross-team attack authorization

**Files:**
- Modify: `internal/core/identity`, `internal/app/authorization`
- Create: `internal/app/matchaccess/` ports and service
- Modify: `internal/adapter/postgres/api_credentials.go`, access/lease stores and HTTP gateway
- Modify: `api/cyberfield.v1.yaml`
- Test: cross-team auth, token bounds, route contract and DB integration tests

- [ ] Add explicit `attack:access`, `observations:read`, `observations:history:read`, `observations:export`, `environment:defend`, `environment:reset:request` policies.
- [ ] Issue attack credentials bound to red seat + target match/assignment/generation; never give red `EnvironmentRead`.
- [ ] Issue blue read credentials bound to blue seat + match and authorized generations; keep management credentials separate.
- [ ] Reject cross-match, wrong-seat and revoked-grant access at every page/chunk/lease continuation. Reject old-generation runtime credentials; explicitly authorized historical reads continue against their pinned generation.

### Task 4: Move scoring ownership to the red seat

**Files:**
- Create: `migrations/011_red_seat_awards.sql`
- Modify: `internal/core/scoring`, `internal/app/scoring`, `internal/adapter/postgres/scoring_store.go`
- Modify: API schemas and contestant clients
- Test: DB integration and race tests

- [ ] Use the immutable revision flag key as the stable objective; record award recipient red seat/team. Add generation-bound FlagInstance records with derivation version and digest; never store plaintext.
- [ ] Use a versioned, domain-separated and unambiguous HMAC encoding of assignment, generation and flag key. Repeated Apply within the same generation reproduces the same value. Generation does not open a new score opportunity.
- [ ] Enforce unique `(campaign, match, red_seat, target_assignment, objective)` (or equivalent immutable objective key), not generation.
- [ ] Validate only the current generation instance inside the same transaction/lock order used by generation switching. Old values return incorrect even if an award exists. Record accepted instance identity in the scoring audit.
- [ ] Review Submit, Award, Progress, verify-flag, standings and history together; no alternate award entry may accept an unverified recipient.
- [ ] Return `score_delta=0` for duplicate awards while exposing prior awarded score separately.
- [ ] Test red-vs-blue submission, wrong target, two red teams, duplicate concurrent submit, reset/submit interleavings and campaign close.

### Task 4 red-seat scoring checkpoint

Submit, solve progress, agent credential creation/authentication and administrative
verify-flag ownership now use the finalized red seat rather than assignment.team_id.
Migration 011 binds every award to its Match and red seat, including campaign/target/payee
foreign keys. The existing assignment/objective unique key remains generation-independent.
The unused arbitrary-payee Award method and its DTOs are removed. A real cross-team fixture
proves the red seat can score while the environment naming team (blue) cannot.

This does not yet separate blue observation credentials or attack/defense packages, nor
expose shared match creation. Those remain Task 3 and the remaining Task 2/2A work. No
claim of playable shared-mode completion is made by this checkpoint.

### Task 3/4 blue observation and seat authorization checkpoint

Observation references, gateway stream/export and scoped credentials now distinguish the
finalized blue seat from the red seat. Red contestants can attack/submit through red-scoped
paths but receive forbidden for observation reads; blue credentials allow only observations
read/export and are rejected by flag submit. Red-seat scoring remains bound by migration 011.
Progress and verify-flag report the finalized red recipient. This is the authorization
foundation, not a defense-command channel: no blue environment mutation or management token
is issued.

Shared Match creation, explicit mode API, separate attack/defense package contracts and
historical-generation permissions still remain. Runtime team_id projections used by resource
naming/access are being removed only as those contracts are replaced; no broad EnvironmentRead
fallback is retained.

### Shared Match creation checkpoint

Campaign Build now persists `mode` (offensive default; adversarial explicit), and an admin-only
Match creation route atomically creates an Assignment, finalized red seat, optional blue seat,
and generation-0 flag instances. Adversarial creation requires blue; offensive accepts either.
Creation rejects non-committed/open campaigns, caps readiness at campaign close, validates all
input identity fields, and is retry-safe for deterministic IDs. Existing ordinary AddTeam remains
red-only offensive enrollment; shared Match creation is the only path for adversarial pairings.

This checkpoint still does not grant seat management to contestants or defense commands. The
next work must make the creation API authorize campaign policy, issue seat-bound attack/observe
credentials, and run a full shared red/blue integration test.

### Task 5: Durable reset request and policy

**Files:**
- Create: append-only reset-request migration numbered after the current published head
- Modify: `internal/app/reset`, coordination and runtime journal ports
- Modify: `internal/adapter/postgres/assignment_store.go`, reset HTTP API and UI
- Test: DB concurrency and interruption/recovery tests

- [ ] Persist request ID, idempotency key, match/assignment, requester seat, reason, approval, state, old/new generation and failure.
- [ ] Add offensive self-reset policy (configured cooldown/limit) and adversarial request+approval policy; no silent default unlimited reset.
- [ ] Persist pending fence before revocation/cleanup so reconciliation cannot recreate the old desired generation.
- [ ] Commit generation advance, new FlagInstance and audit atomically. That commit invalidates the old flag; request admission/approval/fence alone does not. Failed provisioning never re-enables the previous generation.
- [ ] Revoke red and blue old-generation access where applicable, preserve awards/evidence/SLA timestamps, complete durable cleanup, create new generation/source identities and reissue only allowed credentials.
- [ ] Test flag changes across generations, repeat Apply stability, old flag rejection, new flag duplicate score_delta=0, both submit/reset lock orders, rollback before cutover and recovery of previously admitted Apply inputs under the new protocol.
- [ ] Test duplicate requests, concurrent red/blue requests, failure after revocation, restart at every step, old token/package rejection, no cross-match impact and no score changes.

### Task 5 durable request checkpoint (2026-10-10)

Reset admission, quota/cooldown, administrator decisions, request listing/polling and
bounded restart recovery now use the single ResetRequest protocol. Running requests
persist inactive/suspension/revocation intent; existing journal machinery performs cleanup.
Generation/flags/history/request checkpoints commit atomically; ready projection determines
success. The runtime synchronous Reset/ResetWithKey bypass is removed. See
`docs/operations/reset-requests.md` for exact semantics and validation limits.

Actual PostgreSQL and actual application journal recovery (with provider fault simulation)
are verified separately from real Docker/Sysbox/VM E2E. The latter is still pending an idle
isolated environment; no existing host service was stopped for this change.

### Task 6A / 6B: Historical generation directory and blue writeup (separate PRs)

**Files:**
- Create: append-only generation history/reference projection and writeup metadata migration
- Modify: gateway stream/export, observation reference repository, OpenAPI and UI
- Create: blue writeup upload/list/download application service and bounded private storage adapter
- Test: generation scope, export cursor, red denial, reset history and private file handling

- [ ] Add trusted generation listing with start/end/reset reason/source coverage/gaps.
- [ ] Pin generation in stream/export cursors; support blue history permissions and reject red/unknown/future generations.
- [ ] Store blue writeups by match/blue seat with bounded size, private access, version and timestamp; do not parse or score content in this phase.
- [ ] Test G0/G1 separation and late G0 events. An authorized history cursor continues G0 after reset; reject wrong-generation, revoked and cross-match cursors. Test writeup persistence separately.

### Task 7: Verify one VM SysArmor source

**Files:**
- Create: `docs/operations/evidence/2026-10-09-vm-sysarmor-audit.json`
- Modify only after audit: `deploy/vm/`, scenario artifact manifests and source contracts
- Test: isolated new VM only; never inspect or modify active user QEMU disks

- [ ] Identify actual kernel/rootfs hashes and confirm SysArmor install path, version, service, sensor capability, local spool and event sequence.
- [ ] Confirm standalone versus managed export configuration; do not treat `watch/get` as durable catch-up.
- [ ] Verify one controlled exec/exit/connect event locally and record resource overhead and failure boundaries.
- [ ] Keep this task read-only until evidence proves the selected image/runtime is the intended L3 artifact.

### Task 8: Add authenticated SysArmor DataPlane receiver

**Files:**
- Create: narrow `internal/app/observationreceive/` port/service and `internal/adapter/sysarmor/` receiver
- Modify: one canonical archive writer boundary and source registry
- Modify: `api` only for source/generation health if needed
- Test: DataBatch/DataAck integration with disposable receiver and archive writer

- [ ] Bind enrollment epoch, agent/host/VM identity, match/assignment/generation/node; reject guest topology claims.
- [ ] ACK only after canonical archive commit; persist batch/sequence deduplication and retryable/duplicate responses.
- [ ] Test ACK loss, receiver restart, duplicate batches, partial batch rejection, spool replay, clone identity rejection and guest disconnect.
- [ ] Feed existing blue query/export paths; do not create a VM archive or second writer.

### Task 9: Migration, release and multi-node L3 acceptance

**Files:**
- Create: append-only migration checksums/evidence and release manifest update
- Modify: deployment/compose only after Tasks 1–8 pass
- Test: one VM then multi-node L3 isolated E2E, reset/history/blue permissions

- [ ] Initialize clean state, create offensive/adversarial matches, verify foreign keys and score totals through new-model reset/restart drills in disposable PostgreSQL.
- [ ] Build/publish exact backend/web/sensor/VM artifacts by digest; backup before switch.
- [ ] Run red/blue match matrix, reset interruptions, G0/G1 history, writeup, VM reconnect and archive cleanup.
- [ ] Publish limits: guest compromise truth boundary, precommit loss, source outage gaps, retention and capacity.

## Review and completion gates

The working baseline is offensive with optional read-only blue, adversarial with one red and one blue sharing a Match, and generation-bound dynamic flags accepted only for the current generation. Implementation proceeds in the revised P0–P8 order above. Flag rotation is in scope; recurring score epochs remain outside this phase. Before each behavior PR, refine its exact interfaces and tests against the preceding merged implementation; do not invent or enable incomplete contracts.

Schema changes are validated on fresh disposable databases. Final cutover verifies old-instance cleanup and new-model backup/restore without a cross-version runtime compatibility layer. Every HTTP change updates OpenAPI and bidirectional route tests. Every concurrency change runs focused tests then `go test -race`; every source/VM change uses private labeled stacks. CI remains outside this plan unless explicitly added later.
