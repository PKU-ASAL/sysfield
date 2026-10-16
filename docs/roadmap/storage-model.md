# Observation Retention Implementation Plan

## 当前进度（2026-10-16）

已实现第一阶段安全门槛：生产 Tetragon 在捕获前验证宿主精确挂载点、独立文件系统设备及卷标记，后台发布容量快照和明确故障原因。内部 `/health` 与 Prometheus 指标可读；保留现有 quota、canonical JSONL/manifest、消费者游标与 loss counters。部署和升级要求见[运维指南](../operations.md#观测磁盘安全门槛)。

当前已交付封存、逻辑读取、持久队列与可选本地压缩 worker；下文保留分阶段任务说明，S3、回收和管理页面仍待实现。24h/48h/180d 是待负载测量确认的容量及运营目标，不是现有保留保证。迁移已发布至 `024_observation_compression.sql`，后续使用新的序号并固定校验和。

**Goal:** Keep canonical observation evidence available for live queries and historical export without allowing observation growth to fill the system disk or silently stop capture.

**Architecture:** Tetragon remains the sole canonical observation writer. Active segments are written to a dedicated observation filesystem, then sealed, checksummed, compressed and published through a storage catalog; Loki remains the bounded online query copy. A durable archive worker uploads sealed objects to S3-compatible storage, verifies the remote copy and only then permits local reclamation. All readers use a logical segment identity and uncompressed offset, so compression and relocation do not invalidate manifests or cursors.

**Tech Stack:** Go, PostgreSQL migrations, JSONL manifests, Zstandard seekable frames, S3-compatible object storage, Loki, Grafana, Docker Compose, React/Vite admin UI, Go/Python integration tests.

## Global Constraints

- Tetragon is the sole writer of `campaigns/observations`; no second live capture path or WAL may be introduced.
- A committed manifest prefix, event IDs, segment order and logical uncompressed byte offsets are immutable.
- Readers must report missing, truncated, corrupt or interrupted evidence as errors; they must never return a successful empty result.
- Match, Assignment and generation authorization is rechecked for every observation query and export continuation.
- The system must never infer release or evidence completeness from Loki alone.
- The system must preserve actual loss counts and collection gaps in pressure and health evidence.
- Archive maintenance must not block the Tetragon append path; failed compression or upload retains the source segment and retries durably.
- The system must refuse to start observation capture on the system disk when the configured dedicated archive mount is absent.
- Secrets, object-store credentials and plaintext flags must not enter logs, manifests, object metadata or test artifacts.
- Existing PostgreSQL migrations are append-only and checksummed.

## Files and Responsibilities

- `deploy/compose.yaml`, `.env.example`, `deploy/README.md`: dedicated archive mount, object-store settings and startup checks.
- `internal/adapter/observationarchive/`: sealed-segment metadata, logical readers, compression/index format and quota accounting.
- `internal/app/observationarchive/`: storage ports, retention policy and maintenance orchestration without adapter imports.
- `internal/adapter/postgres/`: durable archive task/catalog state and health snapshots.
- `cmd/cyberfield-obs/`, `integrations/tetragon/`: source readiness, append failure classification and maintenance handoff.
- `cmd/cyberfield-archive/`: compression, upload, verification, retry and reclamation worker.
- `migrations/`: archive object/task/catalog tables and health bookkeeping.
- `cmd/cyberfield-gateway/`, `internal/adapter/observationexportarchive/`: unified local/compressed/remote reads while preserving logical cursors.
- `web/src/features/platform/` and `web/src/features/dashboards/`: operator health, retention backlog, gaps and historical restore status.
- `tests/` and `docs/operations.md`: focused tests, failure drills and operational runbooks.

## Phase 0: Baseline and Safety Gates

### Task 1: Freeze the retention contract and measure real workloads

**Files:**

- Create: `docs/superpowers/specs/2026-10-16-observation-retention-contract.md`
- Modify: `docs/architecture.md`, `docs/operations.md`
- Test: `tests/python/test_observation_retention_contract.py`

**Interfaces:**

- Produces the named states `active`, `sealed`, `compressed`, `uploaded_verified`, `reclaimable`, `reclaimed`, and `gap` used by later tasks.
- Defines the logical cursor as `(topology, segment_sequence, uncompressed_offset)` and the required checksum fields.

- [ ] Record the current JSONL/manifest format, consumer checkpoints, export cursor semantics, Loki retention and the current 8 GiB failure behavior in the contract.
- [ ] Define the retention targets: 24-hour remote-outage buffer, 48-hour local cache target, 180-day object-store evidence retention, and explicit operator-controlled preservation.
- [ ] Add a Python contract test that rejects any design fixture lacking logical length, SHA-256, sequence, topology and publication state.
- [ ] Run `python3 -m pytest tests/python/test_observation_retention_contract.py -q` and require PASS before implementation phases.
- [ ] Commit as `docs: define observation retention contract`.

### Task 2: Establish preflight and capacity evidence

**Files:**

- Modify: `cmd/cyberfield-obs/main.go`, `integrations/tetragon/source.go.in`
- Create: `internal/adapter/observationarchive/preflight.go`, `internal/adapter/observationarchive/preflight_test.go`
- Modify: `deploy/compose.yaml`, `.env.example`

**Interfaces:**

- Produces `Preflight(ctx) error`, `CapacitySnapshot() CapacitySnapshot` and readiness reasons consumed by health endpoints and the archive worker.

- [ ] Add a preflight check that verifies the configured archive root is a mounted filesystem with the expected marker file and writable parent, and fails closed when it resolves to the system-disk fallback.
- [ ] Add capacity snapshots for bytes used, bytes free, sealed backlog, compression backlog, upload backlog and estimated time-to-full based on a rolling rate.
- [ ] Emit a stable reason code for `archive_mount_missing`, `archive_near_capacity`, `archive_quota_exhausted`, `remote_backlog`, and `source_unready`; do not hide the underlying error behind a generic restart message.
- [ ] Add unit tests for wrong mount, read-only mount, low free space and healthy mount cases.
- [ ] Run `go test ./internal/adapter/observationarchive ./internal/adapter/observationsource -count=1`.
- [ ] Commit as `feat: add observation archive preflight and capacity evidence`.

## Phase 1: Local Sealing and Compression-Compatible Reads

### Task 3: Add explicit sealed-segment metadata

**Files:**

- Modify: `internal/adapter/observationarchive/archive.go`
- Create: `internal/adapter/observationarchive/seal.go`, `internal/adapter/observationarchive/seal_test.go`
- Modify: `api/cyberfield.v1.yaml` to document sealed-segment metadata returned by operator health

**Interfaces:**

- Produces `Seal(topology string, sequence uint64) (SealedSegment, error)` and `OpenLogicalSegment(ctx context.Context, ref SegmentRef) (io.ReaderAt, error)`.

- [ ] Add a sealed watermark that is published only after file `Sync`, manifest publication and directory `Sync` complete.
- [ ] Store logical uncompressed length, SHA-256, event count when available, compression state and immutable source identity.
- [ ] Ensure active segments cannot be sealed twice and a sealed segment cannot be appended to.
- [ ] Add tests for crash-before-publish, duplicate seal, out-of-order seal and manifest-prefix preservation.
- [ ] Run focused archive tests with `go test ./internal/adapter/observationarchive -count=1`.
- [ ] Commit as `feat: publish immutable observation segment seals`.

### Task 4: Implement seekable compression and logical-offset reads

**Files:**

- Modify: `internal/adapter/observationarchive/`
- Create: `internal/adapter/observationarchive/compressed_reader.go`, `internal/adapter/observationarchive/compressed_reader_test.go`
- Modify: `internal/adapter/observationexportarchive/reader.go`

**Interfaces:**

- Produces `CompressSealedSegment(ctx, ref, dst) (CompressedSegment, error)` and a reader that accepts the same logical `SegmentRef` regardless of physical encoding.

- [ ] Use seekable Zstandard frames with a bounded uncompressed block size and an index mapping logical offsets to compressed frames.
- [ ] Verify decompressed length and SHA-256 before publishing the compressed representation.
- [ ] Keep manifest event IDs, sequence and logical `Bytes` unchanged; store encoding and physical location as separate metadata.
- [ ] Make reads resolve local JSONL, local compressed data and remote-backed data through one reader interface.
- [ ] Add tests proving byte-for-byte logical equality, random offset reads, truncated compressed data, checksum mismatch and interrupted compression.
- [ ] Run `go test ./internal/adapter/observationarchive ./internal/adapter/observationexportarchive -count=1`.
- [ ] Commit as `feat: read sealed observations through seekable compression`.

### Task 5: Add durable local maintenance queue

**Files:**

- Create: `migrations/023_observation_retention.sql`
- Modify: `internal/adapter/postgres/migrate.go`
- Create: `internal/adapter/postgres/observation_retention.go`, `internal/adapter/postgres/observation_retention_test.go`
- Create: `internal/app/observationarchive/maintenance.go`, `internal/app/observationarchive/ports.go`

**Interfaces:**

- Produces durable task operations `EnqueueSeal`, `ClaimMaintenanceTask`, `CompleteMaintenanceTask`, `FailMaintenanceTask` and `ListRetentionHealth`.

- [ ] Add append-only task state with idempotency key `(topology, sequence, operation)` and attempts, deadline, last error and next retry time.
- [ ] Add catalog rows for logical segment identity, physical representations, checksums, publication state and reclaim eligibility.
- [ ] Implement claim replay so a worker restart reuses the same task identity without extending evidence retention silently.
- [ ] Add concurrency tests for two workers, crash after upload, duplicate completion and stale claim recovery; run them with `go test -race`.
- [ ] Commit as `feat: persist observation retention tasks and catalog`.

## Phase 2: Remote Evidence and Safe Reclamation

### Task 6: Add S3-compatible object storage adapter

**Files:**

- Create: `internal/adapter/objectstore/s3.go`, `internal/adapter/objectstore/s3_test.go`
- Modify: `cmd/cyberfield-archive/config.go`
- Modify: `.env.example`, `deploy/compose.yaml`, `deploy/README.md`

**Interfaces:**

- Implements the app port `PutVerified`, `HeadVerified`, `GetRange`, and `DeleteAfterVerification` using an S3-compatible API.

- [ ] Use deterministic object keys containing instance identity, topology, sequence and content hash; never derive campaign ownership by parsing topology strings.
- [ ] Upload with checksum metadata and verify remote length plus SHA-256 by a read-back or provider-supported checksum.
- [ ] Keep delete permission separate from upload/read permission and make deletion opt-in through the retention worker.
- [ ] Add tests using a local S3-compatible fixture for retry, timeout, checksum mismatch, partial upload and idempotent re-upload.
- [ ] Commit as `feat: add verified object-store observation adapter`.

### Task 7: Implement archive worker and safe reclamation

**Files:**

- Create: `cmd/cyberfield-archive/main.go`, `cmd/cyberfield-archive/config.go`, `cmd/cyberfield-archive/worker.go`
- Modify: `deploy/compose.yaml`
- Create: `cmd/cyberfield-archive/worker_test.go`

**Interfaces:**

- Consumes the durable maintenance queue and storage ports from Tasks 4–6.
- Produces transitions `sealed → compressed → uploaded_verified → reclaimable → reclaimed`.

- [ ] Process compression and upload asynchronously with bounded workers, CPU/I/O budgets and a local staging quota.
- [ ] Retry transient failures with durable backoff; retain source JSONL on any verification or remote failure.
- [ ] Mark a segment reclaimable only after the remote object, catalog row, manifest metadata and restore probe all succeed.
- [ ] Keep a restore cache bounded and never reclaim the final verified copy needed by an active export.
- [ ] Add crash-recovery tests at every transition and a test proving remote outage does not stop canonical appends within the configured 24-hour buffer.
- [ ] Run `go test ./cmd/cyberfield-archive ./internal/app/observationarchive -race`.
- [ ] Commit as `feat: add asynchronous observation archive worker`.

### Task 8: Migrate the current instance safely

**Files:**

- Create: `scripts/observation_retention_migrate.py`
- Modify: `docs/operations.md`
- Create: `tests/e2e/unit/test_observation_retention_migration.py`

**Interfaces:**

- Produces a dry-run report and an idempotent migration command that imports existing manifests, computes checksums, seals eligible historical segments and never deletes source files before verification.

- [ ] Require an explicit data-root and instance identity; refuse to operate on an unidentified or mounted production path.
- [ ] Support dry-run output with segment count, logical bytes, estimated compressed bytes, missing manifests and unreadable files.
- [ ] Migrate historical segments in sequence order, preserving existing event IDs and logical offsets.
- [ ] Add a resume file/task identity so interruption resumes without duplicate objects or deletion.
- [ ] Validate a sample and a full manifest after migration; do not reclaim current active segments until the worker is proven.
- [ ] Run the Python unit tests and a disposable fixture migration.
- [ ] Commit as `ops: add resumable observation archive migration`.

## Phase 3: Health, UI and Recovery

### Task 9: Expose observation retention health

**Files:**

- Create: `internal/adapter/httpapi/observation_health.go`
- Modify: `internal/adapter/httpapi/server.go`, `internal/adapter/httpapi/wire.go`, `api/cyberfield.v1.yaml`
- Modify: `cmd/cyberfieldd/main.go`
- Create: `internal/adapter/httpapi/observation_health_test.go`

**Interfaces:**

- Adds an operator-only read endpoint returning source readiness, last commit, loss counters, capacity, compression/upload backlog, Loki lag, remote verification and known gaps.

- [ ] Ensure health is distinct from `/ready`; a healthy control plane must not imply a healthy observation source.
- [ ] Return per-campaign and per-Match evidence coverage without exposing host paths or secrets.
- [ ] Add tests for healthy, source-stopped, quota-exhausted, remote-backlog and corrupt-segment states.
- [ ] Update OpenAPI and consumer contract tests.
- [ ] Commit as `feat: expose observation retention health`.

### Task 10: Add admin retention and evidence status view

**Files:**

- Modify: `web/src/features/platform/overview-page.tsx`, `web/src/features/dashboards/pages.tsx`
- Test: `tests/e2e/test_platform.py` and the existing browser fixture files used by `npm --prefix web run test:browser`

**Interfaces:**

- Consumes the operator health endpoint from Task 9 and shows distinct `searchable`, `archived`, `restore-required`, `gap`, and `capture-stopped` states.

- [ ] Show local bytes, remote verified bytes, backlog, estimated time-to-full, last successful commit and known loss intervals.
- [ ] Show evidence status by Match, Assignment and generation; do not infer completeness from score or Loki presence.
- [ ] Link recent logs to the correct Match Explore URL and preserve the current authorization flow.
- [ ] Add loading, empty, failed and stale-response tests; run the production browser suite.
- [ ] Commit as `feat: show observation evidence health in admin console`.

### Task 11: Add operational recovery and loss drills

**Files:**

- Modify: `docs/operations.md`
- Create: `scripts/observation_retention_check.py`
- Create: `tests/e2e/unit/test_observation_retention_recovery.py`

**Interfaces:**

- Produces a read-only verification command that checks archive, ownership, catalog, consumer cursors, object-store objects and database rows without resetting production cursors.

- [ ] Document independent-disk mount checks, object-store credentials, backup scope, retention hold, restore-to-isolated-instance and emergency stop rules.
- [ ] Exercise Loki outage, object-store outage, worker crash, corrupt segment, full local disk and Tetragon restart; record actual loss/coverage evidence.
- [ ] Verify a complete export from local compressed data and from object storage after local reclamation.
- [ ] Run `make build`, `make check`, `go test ./... -count=1`, `go test -race ./...`, and the focused Python/E2E unit suites.
- [ ] Commit as `test: verify observation retention recovery paths`.

## Rollout and Rollback Gates

1. Provision and mount the independent archive disk; refuse startup if the marker and filesystem checks fail.
2. Deploy health/preflight reporting before enabling compression or remote deletion.
3. Run the migration in dry-run mode, then upload and verify a sample without reclaiming anything.
4. Enable compression while retaining original JSONL until full export and restore probes pass.
5. Enable remote-backed reads for a test Match in an isolated instance, then production reads.
6. Enable local reclamation only after a complete recovery drill and operator sign-off.
7. Roll back by disabling maintenance and deletion workers; leave canonical appends and existing JSONL reads active. Never roll back by deleting catalog, journal, manifest or database rows.

## Final Verification

- `make build`
- `make check`
- `go test ./... -count=1`
- `go test -race ./...`
- `python3 -m pytest tests/python tests/e2e/unit -q`
- `npm --prefix web run test:browser`
- Isolated real Tetragon → canonical archive → Loki → gateway test with an independent archive disk and at least one object-store outage/recovery cycle.


## 本地封存基础接口进度

已增加源 writer 显式 Seal 与只读逻辑段接口，并接入 NDJSON 导出。侧车记录不可变摘要，保留原 manifest 字节结构及旧快照前缀。已关闭段自动封存和本地压缩已接入；历史迁移 CLI、完整取证 ZIP 侧车收集与远端表示尚未接入；因此此进度不等于启用自动 retention。详见[本地封存说明](../operations.md#本地-segment-封存基础接口)。

## 持久维护队列进度

已追加迁移 `023_observation_retention.sql`，提供 segment catalog 和幂等维护任务队列。PostgreSQL adapter 支持唯一 enqueue、SKIP LOCKED claim、过期 lease 重放、随机 lease token fencing、durable backoff 和 sealed identity 幂等校验。可选 worker 已接通 sealed→compressed 原子事务；更后续状态、对象存储和回收尚未开放。

## 压缩表示进度

新增独立 `internal/adapter/observationcompression`：固定 zstd 版本、1 MiB 独立 frame、逻辑/物理索引、seal 身份验证、临时文件发布和完整 SHA-256 校验。canonical sensor 不引入该依赖，源 JSONL 永不删除。可选队列 worker 已调度压缩并原子推进 catalog；远端 Range、回收和管理 UI 仍未实现。

## 本地调度与 worker 进度

已接通 Tetragon 已关闭段后台封存、只读 seal 发现、原子 catalog+compress 入队，以及 opt-in `cyberfield-archive` 本地压缩进程。迁移 `024_observation_compression.sql` 持久记录已验证本地表示；表示、`sealed → compressed` 和任务完成原子提交。具备固定租约 token fencing、文件发布后的重试验证、独立目录锁和 staging 配额。没有远端上传或源回收；本地压缩读取可显式启用，活动未轮转段不会被周期扫描封存。

## 压缩读取接入进度

可选配置已将 NDJSON、完整取证 ZIP、Loki replay 和进程消费者接入统一表示解析器。发布 seal+索引后优先读压缩表示，校验失败显式报错；manifest、事件 ID、逻辑 offset 与快照前缀不变。ZIP 从逻辑字节重建 canonical 条目。Loki 仍依赖原 JSONL 时间戳元数据，因此源回收尚未允许。下一阶段为远端验证保全及其读取/恢复契约。

## 远端保全范围调整

用户决定暂时只交付接口，真实对象存储联调后置。已定义 provider-neutral RemoteEvidenceStore（PutVerified、Verify、OpenRange）、逻辑/物理对象身份、版本验证回执、范围边界、错误契约和内存测试替身。没有真实 S3 实现、依赖、配置、迁移、worker 调度或远端删除；下文 Task 6–8 的真实外部 I/O 与回收门槛仍待后续授权阶段实施。现有本地压缩及读取保持原行为。
