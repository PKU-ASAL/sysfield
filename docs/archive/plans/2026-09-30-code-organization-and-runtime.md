# CyberField 组织与运行状态实施批次计划

> **For agentic workers:** Use this document to scope independent work packages. Execute each package sequentially with its stated acceptance checks; delegation is optional and requires session authorization.

**Goal:** 统一平台与 E2E 的部署定义、实例上下文和数据生命周期，保留已工作的业务架构。

**Architecture:** 保留 Go core/app/adapter 与 React feature 布局。运行状态采用命名卷与实例目录混合；运维共用实例解析和 Compose 调用。每批独立评审，先修可导致越界的运维行为，再验证部署一致性和数据迁移。

**Tech Stack:** Go、PostgreSQL、Python、Docker Compose、React/Vite、Sysbox、WireGuard、Prometheus/Loki。版本以当前锁文件和已验收服务镜像为准，本计划不顺带升级依赖。

**实施状态（2026-09-30）：** B0–B5 的代码与运维工具已落地，B6 已标注制品依赖；逐批验证结果见 [实施记录](../design/2026-09-30-runtime-implementation.md)。下面的原始复选项包含实际迁移、全栈验收和恢复演练，不因单测通过而批量勾选。清理实现采用已存在的认证归档流程，保留历史，不再提供直接删库路径。

## Global Constraints

- 日期 2026-09-30；基线 `fb118f2`；状态为规划，所有实施复选项初始未完成。
- 设计依据：[代码组织与运行状态设计](../specs/2026-09-30-code-organization-and-runtime-design.md)。
- 本文是跨子系统的实施分包与验收计划，不伪装为已经写好的完整实现补丁。每批实施时先收窄到具体行为和失败用例，再编写代码；不按本文批量自动移动文件。
- 不改已发布迁移，不变更 API 行为、计分规则和数据库事务边界。
- 不迁移、删除真实数据，不在设计阶段启动或停止服务。实际迁移必须选定明确实例与维护窗口。
- 数据库和现有命名卷保持身份；任何重命名 project 的工作都必须显式处理卷映射。
- 本轮只支持单宿主一个活跃数据面；E2E 使用专用 runner，禁止声称不同 Compose project 已提供完整宿主隔离。
- 保留现有认证、权限、重启恢复与归档清理回归；本地通过的普通 Go 测试不能代替数据库集成测试。
- 秘密不写报告或快照；Compose 配置检查应只输出删去环境值后的结构。

## 1. 批次顺序与依赖

```text
B0 基线与入口说明 ── B1 实例上下文与清理边界 ── B2 共用部署与 E2E
                                                  │
                                                  └── B3 目录归位
B1 ── B4 状态迁移与恢复 ──────────────────────────────────────┐
B2 ── B5 观测与能力验收 ──────────────────────────────────────┤
B0 ── B6 场景交付来源（独立外部依赖）──────────────────────────┤
                                                            └── 发布复验
```

B3 可以在 B2 后独立合入；B4 不需要先移动 Go 或前端目录。B6 的缺镜像只阻塞对应 L3 场景，不能使其他已验证场景无法交付。A10 的读模型与动态计分不进入此关键路径。

## 2. B0：基线、构建输入与事实说明

**关联：** A04、A12、A13。

**文件：** 修改 `.dockerignore`、`deploy/compose.yaml` 注释、`tests/python/test_stack_parity.py`、`docs/operations.md`；新增 `tests/python/test_build_context.py`、`deploy/README.md`。不移动运行目录。

**输入 → 输出：** 当前 checkout → 明确的支持矩阵、构建输入边界与检查基线。

- [ ] 记录 Git 基线、当前测试套件与实际服务清单。部署说明区分平台栈、独立 dsh、测试替身。
- [ ] 用临时假秘密文件验证 `.env.dsh`、其他本地环境文件、运行数据和备份不进入实际 Go 构建上下文；检查只显示 sentinel 是否存在，不读取用户秘密。保留构建所需的公开示例文件。
- [ ] 收紧根构建上下文规则，明确 `deploy/cyberfield/.dockerignore` 的历史位置；不能只新增另一份不被实际构建使用的规则。
- [ ] 将现有“无特权控制面”描述改为准确的能力矩阵，列出 sysbox-api 的 Docker socket。更新相应测试名称与断言，防止错误保证继续传播。
- [ ] 文档明确第一阶段数据面独占宿主；无本机 Docker 访问时需外部 Sysbox，而非仅关闭 dataplane profile。
- [ ] 运行相关 Python 用例及 `git diff --check`，按本批文件单独提交。

**验收：** 假秘密没有进入实际构建上下文；检查覆盖 mount 能力，不只是 privileged/cap_add；文档不再把规划当已完成。

## 3. B1：统一实例上下文并限制清理范围

**关联：** A02、A03、A05、A06。

**文件：** 新增 `scripts/instance.py`、`scripts/compose.py`、`tests/python/test_instance.py`、`tests/python/test_reset_scope.py`；修改 `scripts/cyberfield.py`、`scripts/cleanup.py`、`scripts/lib.py`、`scripts/e2e_cleanup.py`、`Makefile`、`tests/python/test_cli.py`、`tests/e2e/harness/stack.py`。

**接口契约：**

| 接口 | 输入 | 输出 |
|---|---|---|
| `InstanceContext` | 不可变字段：project: str、env_file: Path、data_root: Path、backup_root: Path、profiles: tuple[str, ...]、api_url: str | 规范化后的实例描述 |
| `resolve_instance` | 关键字参数 project: str 或 None、env_file: Path、caller_cwd: Path、environ: Mapping[str, str]、profiles: tuple[str, ...] 或 None | InstanceContext；冲突抛 ValueError |
| `compose_argv` | instance: InstanceContext；关键字 compose_files: tuple[Path, ...]、args: Sequence[str] | list[str]，仅构造命令不执行 |

这是接口契约，实际实现由本批失败用例约束。解析器只读环境配置并校验，不能建立目录、触碰数据库或生成新身份；执行器通过 argv 调用，不拼接 shell 字符串。

- [ ] 先补不同 cwd、空 profiles、project 不一致、带空格路径、旧相对 DATA_DIR、SYSBOX 旧覆盖冲突的失败测试。环境文件解析必须明确支持的格式，不能直接 source 任意 shell 文件；不把环境文件内容记录到断言输出。
- [ ] 实现解析器，路径按设计固定基准转绝对路径。默认开发路径含 project；生产和 E2E 参数明确独立。
- [ ] CLI、Make 与 reset 同步接入；服务命令转发到 compose.py，不能保留两套参数解析或产生 CLI/Make 递归。现有公开命令保持兼容，新增参数写入 help。
- [ ] 建立 reset 清单：目标实例 DB 导出的 assignment/topology 集合、可信 provider/运行记录与实际对象交叉验证。仅凭 cf- 名称或数据库存在一个同名 ID 不算共享 Sysbox 下的所有权证明。
- [ ] 移除全局前缀 Docker 删除兜底；查询失败、归属模糊、资源 destroy 失败时报告非零并保留数据库记录供重试。不得先 TRUNCATE 再发现环境未销毁。
- [ ] 默认不支持多个实例共享同一 Sysbox 资源命名空间；若现有部署如此配置，reset 必须拒绝猜测，直到具备可靠所有权映射。
- [ ] 新增只读预检：检查活跃数据面接口、网络和固定端口约定；有冲突时启动前失败，不删除已有对象或自动挑另一组未经验证的端口。
- [ ] 先通过命令替身测试，再在明确一次性环境验证普通比赛形态 decoy 不受影响。现有 E2E cleanup 实机用例不替代普通 reset 的验收。

**测试矩阵：**

| 输入 | 预期 |
|---|---|
| 目标实例为空，宿主存在 cf-* decoy | 无删除操作 |
| 两个 project 存在，reset 指定 A | 只停止/查询/修改 A 的服务与已确认归属对象 |
| provider 查询失败或对象归属不明 | 非零退出；无扩大范围的 fallback |
| 一个 destroy 失败 | 记录失败，保留待处理状态；不能输出整体清空成功 |
| 命令从仓库外执行 | 解析出的配置、数据根和卷目标与仓库内执行一致 |
| 已有数据面占用宿主资源 | 预检拒绝，不改现有网络规则 |

**命令：** `python3 -m pytest tests/python/test_instance.py tests/python/test_reset_scope.py tests/python/test_cli.py tests/python/test_e2e_cleanup.py -q`。预期全部通过，且失败注入用例确实观察到零越界变更。

## 4. B2：基础 Compose + 测试 overlay

**关联：** A01、A06、A11；依赖 B1。

**文件：** 修改 `deploy/compose.yaml`、`tests/e2e/harness/stack.py`、`tests/e2e/unit/test_stack.py`、`tests/python/test_stack_parity.py`、`Makefile`、`.gitea/workflows/test.yaml`、`tests/e2e/README.md`；新增 `tests/e2e/compose.override.yaml`；将 `deploy/env/e2e.env` 移到 `tests/e2e/env/e2e.env`；完成切换后删除旧 `tests/e2e/compose.yaml`。

**输入 → 输出：** InstanceContext + 基础文件 + overlay → 可核对的最终服务定义与测试专属存储。

- [ ] 用临时测试配置解析生产形态和 E2E 形态，比较服务 build/entrypoint/镜像、容器内端口、volume 目标与网络模式；只对明示的测试差异放行。
- [ ] 测试在 overlay 引入重复端口/生产 bind path 时必须失败；验证实际解析行为，不能用“文件包含 service 名称”代替。
- [ ] 编写仅包含 mock UAAA 与测试差异的 overlay；E2E DB/工作区/身份/报告全部属于本轮测试，生产主密钥和 WG 身份不能回退加载。
- [ ] 对 host 网络服务逐项验证宿主访问 URL 与发布端口。保持隔离规则支持的配置；不能随机化某端口但留下写死的防火墙约定。
- [ ] harness 接入共享 argv；默认比赛 E2E 启用 dataplane，观测验收显式启用 telemetry/host-observer。测试数据库入口使用同一基础定义及独立项目。
- [ ] 最终解析测试通过后才删除旧 E2E 完整服务清单，并更新 README 与所有命令引用。
- [ ] 在专用 runner 运行既有 4 项全流程测试，包含新管理网段真实报文探测；保存脱敏摘要、清理结果和对应 commit。

**命令：**

```sh
python3 -m pytest tests/python/test_stack_parity.py tests/e2e/unit/test_stack.py -q
make test-db PROJECT=cyberfield-layout-review
make test SUITE=e2e-allinone PYTHON=python3
```

后两条仅在具备权限且明确一次性的测试环境执行；不能为运行它们停止用户当前比赛。验收必须包含旧配置可重启恢复、跨队 API/网络隔离、错误 flag、准确计分及归档回收。

## 5. B3：部署文件归位

**关联：** A03/A13 的源码组织部分；依赖 B2，独立于真实数据迁移。

**路径映射：**

| 原路径 | 新路径 |
|---|---|
| deploy/cyberfield/Dockerfile | deploy/images/cyberfield.Dockerfile |
| deploy/cyberfield/prometheus.yml | deploy/config/prometheus/prometheus.yml |
| deploy/cyberfield/tetragon-stream.sh | deploy/scripts/tetragon-stream.sh |
| deploy/sysbox/sysbox.yaml | deploy/config/sysbox/sysbox.yaml |
| deploy/tetragon/tracingpolicy.yaml | deploy/config/tetragon/tracingpolicy.yaml |
| deploy/grafana/provisioning/ | deploy/config/grafana/provisioning/ |

**其余文件：** 更新 `deploy/compose.yaml`、Dockerfile 内 COPY、测试和相关部署文档引用。保留 `web/Dockerfile`、`web/nginx.conf` 与 `deploy/dsh/`。

- [ ] 保存迁移前脱敏的最终配置结构；对每个路径验证构建输入和 bind target。
- [ ] 移动受版本控制的配置文件，同一提交更新引用；删除历史搬迁叙述，按当前职责组织 Compose 段落。
- [ ] 对比解析结果：允许配置文件 source 路径变化，服务行为、数据 source、端口、命令、权限不得变化。
- [ ] 对本地残留空目录只报告。`deploy/sysbox/.sysbox` 等数据路径不随 git mv 搬迁，不因目录不再受源码引用而删除。
- [ ] 运行构建与相关配置测试；commit 只包含路径归位，不夹带数据迁移或业务改动。

**验收：** 新 checkout 的 deploy 清晰且可构建；已有安装仍使用相同数据挂载；文档和脚本无活跃旧配置路径引用。

## 6. B4：状态目录迁移与完整恢复演练

**关联：** A03、A07；依赖 B1，实际迁移在 B3 后可采用最终配置位置。

**文件：** 修改 `.env.example`、`deploy/compose.yaml`、`scripts/instance.py`、`Makefile`、`docs/operations.md`；新增 `scripts/state_migration.py`、`tests/python/test_state_migration.py`、`docs/operations/state-and-recovery.md`。备份执行脚本按此批实际接口新增，不更改现有 backup-db 含义。

**输入 → 输出：** 实例清单与明确的旧/新绝对路径 → 预检报告、维护窗口迁移记录和可验证恢复结果。

- [ ] 清点 bind mounts、命名卷、密钥来源、Sysbox 身份、数据库与活跃资源；清单只记录路径/标识，不记录秘密正文。
- [ ] 迁移工具默认只读预检；源不存在、目标非空且来源不明、旧路径解释冲突、属主无法保留时停止。
- [ ] 以一次性 fixture 覆盖 root-owned 文件、只读文件、链接、复制中断、目标磁盘不足和权限不足；失败必须保留源。不要对整棵数据目录盲目跟随外部链接。
- [ ] 制定并执行维护窗口：暂停相关写入，备份平台 DB 和 Sysbox DB，复制所需 workspace/identity，保留命名卷映射、主密钥和 WG 身份。
- [ ] 验证新路径启动与原身份一致、原记录可读、原环境能查询、接入恢复符合预期；新位置接受写入后不得直接回切旧副本。
- [ ] 将备份恢复到独立受控环境，验证用户/队伍/比赛/成绩、Sysbox 元数据与关键文件关联。不得把恢复出的活跃 peer 自动连接生产数据面。
- [ ] 备份副本与 reset 范围分离，记录备份版本、校验摘要、时间窗和恢复命令；旧路径回收作为独立维护步骤。

**验收：** 有成功恢复证据，而不只是 dump 文件存在；失败迁移可保留源并安全重试；没有卷身份变化、秘密再生成或意外重建全部场景。

## 7. B5：运行可见性、保留策略与健康语义

**关联：** A08、A11；依赖 B2；不顺带建设通用历史观测平台。

**文件：** 修改 `cmd/cyberfield-obs/main.go` 及对应测试、最终位置的 `deploy/scripts/tetragon-stream.sh`、`deploy/compose.yaml`、Prometheus/Loki 配置、`internal/adapter/httpapi/handlers.go` 与路由/契约测试；扩展 `tests/e2e/` 的观测专项验收。

- [ ] 先分别定义 liveness（进程）、控制面 readiness（必要存储/初始化）、平台能力诊断（Sysbox/WG/观测）与比赛 smoke；可选遥测失败不得伪装成核心控制面进程死亡。
- [ ] readiness 保留独立路由与非秘密输出；沿用当前 /health 存活语义，避免改变已有消费者解释。
- [ ] 取流失败、EOF、Loki 丢批和磁盘写失败可观察；不再吞掉取流 stderr。启动依赖和重试均有限制，禁止高频空转掩盖采集器故障。
- [ ] 原始事件文件实现有界轮转与句柄释放，轮转不丢失当前写入；明确按 topology 归属，不能重新解析 campaign 名。
- [ ] 为容器日志、原始文件、Loki 与指标分别配置容量/期限；原始审计证据按比赛保留要求保护，未定义该要求时不得自动删除历史比赛证据。
- [ ] 明确 Loki 目前是查询副本，失败批次不自动补发；若用户要求完整历史查询，再设计带检查点的重放，不把无限内存重试当可靠队列。
- [ ] 验收真实事件经 Tetragon→obs→文件/Loki→gateway 可读取，跨 assignment 访问被拒；演练 Loki 暂停和取流失败时的可见性与恢复。

**验收：** 核心比赛成功和观测成功分别报告；查询缺口明确可见；磁盘/文件句柄使用可控；不宣称仅凭 /health=200 平台已可比赛。

## 8. B6：场景交付来源

**关联：** A09/F06b，独立外部依赖。

**文件：** `campaigns/scenarios/archive-test-L3-five-tier/`、`campaigns/scenarios/archive-test-L3-tree-alpha/`、`docs/archive/design/scenario-artifacts.md`、`docs/archive/design/sysbox-gaps-and-sync.md` 与现有赛题入口说明。

- [ ] 对每个缺来源制品要求贡献者提供可重建配方、可导入制品或可拉取引用之一；确认内容与钉定摘要一致。
- [ ] 来源未齐的场景明确标为不可交付，不因 test-* 命名让用户自行猜测。
- [ ] Sysbox OCI preflight 修复在其仓库完成并发布后，再以已验证版本消费；不在 CyberField 新建并行镜像目录契约。
- [ ] 在目标环境创建这两个场景并验证其节点/flag/SLA；通过后才关闭 F06b。

**验收：** 新主机或明确预装制品的主机能按书面步骤复现；仅本机偶然已有镜像不算交付完成。

## 9. 延后且有触发条件的工作

| 工作 | 触发条件 | 约束 |
|---|---|---|
| HTTP DTO 从 postgres 局部抽离 | 对应 feature 要改 API 或需要另一存储实现 | 一次一个 feature；不移动全库 DTO |
| 动态计分接入 | 比赛明确要求衰减规则 | 单独定义事务/幂等/排名语义，不能混入部署整理 |
| 多控制面副本 | 有明确容量或可用性需求 | 设计持久租约、竞争与恢复，不扩大现有进程锁承诺 |
| 同宿主多数据面 | 确需并行实例且不能使用独立 runner | 统一接口/网段/防火墙链/端口/所有权，实机隔离验收 |
| 完整历史观测与可靠补发 | 有明确保留期、查询与审计需求 | 基于现有文件和 Loki 明确一致性；不先引入新平台 |

## 10. 发布复验与记录模板

基础回归：

```sh
go test ./... -count=1
go vet ./...
python3 -m pytest tests/python tests/e2e/unit -q
npm --prefix web run build
npm --prefix web run test:browser -- --workers=4
git diff --check
```

还必须分别记录一次性 PostgreSQL 集成、实际 Compose 解析、隔离全栈 E2E、清理 decoy 保护、恢复演练和观测专项结果。未运行项标为未运行，不能由基础回归替代。

每批记录：Git commit、运行环境/镜像、实际命令、通过/失败/跳过、测试资源归属、清理结果和未覆盖边界。不使用主观完成百分比。

本次规划验证只检查文档链接、路径、前后约束和 diff；没有执行上述会创建服务或修改数据的验收命令。
