# CyberField 代码组织、部署与运行状态设计

日期：2026-09-30。审查基线：`fb118f2`。状态：设计已确认，代码实施与待验收边界见 [实施记录](../design/2026-09-30-runtime-implementation.md)。下文保留设计时的基线描述。

范围：仓库组织、部署入口、实例状态、运维生命周期，以及与这些边界直接相关的架构问题。本文记录代码静态复核结果，不代表新的实机验收。此前 F01–F05 的验收结果以 [repository-review](../reviews/repository-review.md) 的具体条目为准，不因本次整理撤销或扩大其覆盖范围。

## 1. 决策与替代方案

采用增量收敛：保留 Go 模块化单体的 core/app/adapter、现有前端 feature 目录、数据库和 Sysbox/WireGuard 边界；统一部署来源、实例上下文与运行状态规则。

比较的三条路径：

| 方案 | 收益 | 代价与结论 |
|---|---|---|
| 只整理 deploy 文件夹 | 改动小、目录更易读 | 无法解决两套服务清单、跨实例 reset、备份不完整；不作为完整方案 |
| 保留架构，收敛部署和运维边界 | 修复实际漂移并控制迁移范围 | 需要配置解析、归属验证和真实 E2E；推荐 |
| 重做业务模块布局、拆服务或统一新平台层 | 可重新定义所有边界 | 现有证据不足，扩大事务和迁移风险；不采用 |

存储采用命名卷与受控宿主目录混合：数据库等已有卷保持不动，需浏览、导出或迁移的 Sysbox 状态与观测文件使用实例专属路径。全部改 bind mount 会引入不必要的数据库权限和迁移工作；全部改命名卷则降低文件可见性。

## 2. 目标代码组织

```text
cyberfield                       # 保留 shell 入口
Makefile                         # 保留公开命令，逐步变为明确参数的薄入口
cmd/<executable>/                # 配置、依赖装配、进程启动和关闭
internal/
  core/<domain>/                # 纯领域规则；保留现有包
  app/<use-case>/               # 用例与端口；保留现有包
  adapter/<technology>/         # HTTP、PostgreSQL、Sysbox、WireGuard 等
web/                            # 前端独立构建单元
  Dockerfile                    # 保留在应用附近
  nginx.conf
  src/app/                      # 路由、布局、入口
  src/features/<feature>/       # 业务页面、交互与 feature 内部组件
  src/components/ui/            # UI 原语
  src/lib/                      # 小型、无业务编排的公共工具
scripts/
  cyberfield.py                 # 参数解析与命令分发
  instance.py                   # 新增：实例上下文解析与校验
  compose.py                    # 新增：统一 Compose argv 构造与调用
  cleanup.py                    # 实例范围 reset；不再扫描全宿主前缀
  e2e_cleanup.py                # 保留测试归属专用清理入口
  campaign.py / scenario.py     # 保留面向平台 API 的脚本
  lib.py                        # 逐步移出运维上下文，保留 API/赛题公共辅助
deploy/
  README.md                     # 唯一部署导航、组合方式、状态位置
  compose.yaml                  # 平台服务基础定义
  images/cyberfield.Dockerfile   # Go 多二进制镜像
  config/
    sysbox/sysbox.yaml
    prometheus/prometheus.yml
    grafana/provisioning/
    tetragon/tracingpolicy.yaml
  scripts/tetragon-stream.sh    # 容器内辅助，与宿主运维脚本区分
  dsh/                          # 独立选手工具，保留共享镜像与两个 target
tests/
  architecture/                # 依赖约束与结构检查
  contract/                    # 现有 HTTP/业务契约
  python/                      # CLI、部署和清理行为测试
  e2e/
    compose.override.yaml      # 仅差异及测试替身，不复制生产服务实现
    env/e2e.env                # 从 deploy/env/e2e.env 移入
    services/mock-uaaa/
    harness/
    unit/
migrations/                    # 已发布迁移只追加
campaigns/scenarios/            # 赛题源码；大制品不混入部署目录
docs/                          # 当前契约、设计、历史分开
```

这是最终职责图，不要求一次移动全部文件。新增脚本只有在接管实际职责时才创建；不建立新的 Python 框架、Go platform/domain/infra 层或通用 repository。

### Go 与前端边界

- `core` 保持现有无 IO 约束；`app` 通过端口访问外部系统。保留 `tests/architecture/boundaries_test.go` 的约束。
- HTTP 路由及 JSON 映射留在 adapter；现有生命周期、provision、reset 等用例不重新分散到 handler 或脚本。
- `httpapi/ports.go` 目前暴露 PostgreSQL Row 类型。这是已知依赖耦合，不是本轮发布阻塞。触碰具体 feature 时再将其读模型移到该 feature 的 app 包，SQL 映射留在 postgres；禁止为搬类型一次改遍全库。
- 生产计分当前在 PostgreSQL 事务中完成校验与固定分写入。不要为了让 core/scoring 被调用而改变规则、移动事务边界或解除生命周期/assignment 的锁序。动态计分另立功能设计。
- 前端保持现有 feature 划分；不为了和 Go 包名一致重排页面。仅在真实复用出现时提升公共组件。
- 当前一个 Go 镜像承载多个可执行文件可以保留；本轮不拆七套 Dockerfile。构建上下文与秘密排除应先于镜像细分。

## 3. 单一服务定义与测试差异

基础 Compose 声明平台服务、容器内端口、挂载目标和依赖。E2E overlay 只覆盖测试所需的发布端口、一次性存储、测试凭据来源、恢复周期与 mock OIDC；同一服务的 build/entrypoint 不在第二份清单维护。

现状：`tests/e2e/harness/stack.py` 的 COMPOSE_FILE 仍指向独立的 `tests/e2e/compose.yaml`；`deploy/env/e2e.env` 尚未接入该全栈启动路径。现有 parity 用例检查基础配置，不证明最终 E2E 与生产的服务一致。

实施规则：

1. 先生成两种配置的解析结果并核对，再替换 harness，最后删除独立测试服务清单。
2. 配置以最终解析结果为准。尤其必须验证端口和 volume 没有因合并规则同时保留生产项与测试项；不能只断言 overlay 文本存在。
3. 多文件组合的相对路径基准固定为基础部署文件的位置；测试替身 build 路径和所有 bind source 均在测试中解析为预期绝对路径。
4. 环境文件从明确参数加载，不能依赖当前工作目录或悄悄读入仓库生产 `.env`。生成的 E2E 凭据与随机端口由 harness 注入，不输出完整配置中的秘密。
5. 需要哪些 profile 就显式启用哪些。核心比赛 E2E 可选择 dataplane；观测链路另有包含 telemetry/host-observer 的验收，不能把后者算成已由比赛 E2E 覆盖。
6. OIDC 替身、随机端口、测试数据与测试凭据只存在于测试配置；生产默认值不为测试方便而降低。

## 4. 实例上下文是运维边界

引入一个宿主侧 `InstanceContext`，内容包含 project、env_file、data_root、backup_root、profiles，以及供宿主调用的 API URL。它只描述部署实例，不复制 campaign、assignment 或 Sysbox 资源状态。

建议字段约定：

| 字段/参数 | 约定 |
|---|---|
| project / `--project` | 沿用 PROJECT/COMPOSE_PROJECT_NAME 的语义，解析后两个值必须一致 |
| env_file / `--env-file` | 绝对路径，显式选择；测试不回退到生产文件 |
| data_root / `CYBERFIELD_DATA_DIR` | 开发默认 `<repo>/.cyberfield/<project>`；生产显式设置，如 `/var/lib/cyberfield/<project>` |
| backup_root / `BACKUP_DIR` | 独立路径；生产应配置独立存储目标；不在 reset 删除范围内 |
| profiles / `--profiles` | 明确传入，允许显式空集合；CLI 与 Make 一致 |
| API URL | 区分宿主访问 URL 和容器间 URL；不能把 host.docker.internal 作为宿主 CLI 默认地址 |

路径在统一入口解析成绝对路径后再传入 Compose 和 Python。新增 CLI 参数相对调用者工作目录解析；环境文件中的相对路径相对该环境文件目录解析。不同含义不得复用同一个未经解析的相对字符串。

旧 `CYBERFIELD_DATA_DIR=../.cyberfield` 按原 Compose 基准指向仓库目录；新解析器不得静默改变它的含义。升级预检必须识别旧路径并输出旧、新绝对位置，要求显式配置最终路径后才迁移。旧 SYSBOX_HOST_HOME_DIR/CACHE_DIR 覆盖保留为兼容输入；若与新布局冲突，报错而非选择一个继续运行。

`make` 和 CLI 暂时保留现有公共命令名。最终服务操作均调用 `scripts/compose.py` 构造 argv，Python 的实例解析不再散落于 lib.py、cleanup.py 和 harness；禁止 CLI→Make→同一 CLI 命令的递归。业务脚本经 API 工作，直接 SQL 仅限隔离测试辅助与明确的维护流程。

## 5. 运行数据和存储所有权

```text
<data_root>/
  sysbox/                       # Agent identity、workspace、run 元数据
  cache/sysbox/                 # 可验证来源的制品缓存
  campaigns/                    # 保留现有比赛日志及观测相对结构
    <campaign>/logs/
    observations/<topology>/events.jsonl
  test-artifacts/<run-id>/      # 仅测试实例使用，有限期保留
```

保留 `campaigns/observations/` 是迁移兼容选择：本轮先改变根路径，不同时改变事件文件布局，避免已有记录失去可发现性。可在后续独立迁移中改成根级 observations，但不是本轮目标。

| 存储 | 所有者 | 默认介质 | 删除/恢复规则 |
|---|---|---|---|
| 平台 PostgreSQL | cyberfieldd | 现有 cyberfield-pg 命名卷 | 停服/更新保留；逻辑备份，验证恢复后才能判备份有效 |
| Sysbox PostgreSQL | Sysbox API/agent | 现有 sysbox-postgres-data 卷 | 与 Sysbox workspace/identity 成套恢复 |
| Sysbox home | Sysbox | `<data_root>/sysbox` | 不是缓存；保留身份和运行文件，按属主与权限迁移 |
| Sysbox cache | Sysbox | `<data_root>/cache/sysbox` | 只有来源可重新取得且未被使用的对象可清理；唯一制品副本不算可丢缓存 |
| service-tokens | 控制面生成，采集器读取 | 现有受控命名卷 | 与数据库身份记录协调恢复；读者只读挂载，不自动重建整组身份 |
| 原始观测与比赛日志 | obs / CLI | `<data_root>/campaigns` | 容量、轮转和保留期必须显式配置；归档比赛不立即删除证据 |
| Loki/Prometheus/Grafana | 对应服务 | 现有命名卷 | 定义保留与恢复要求；Grafana 可重建配置与用户修改需区分 |
| master key / WG 私钥 / 控制凭据 | 运维配置 | 受保护的环境配置或秘密文件 | 不提交、不日志输出、不随升级重生成；备份需受保护 |
| dsh home/workspace | 独立选手工具 | 单独可配置目录 | 正式使用不依赖 /tmp 的长期保留；平台 reset 不删除选手工作区 |
| 场景容器、网络、netns、peer | Sysbox / 数据面 | Docker 与宿主运行对象 | 通过所有者 API 和归属证据回收，不用 rm -rf 或全局 prune |

一个实例的数据不全在 data_root：命名卷、数据库、受保护配置和宿主运行资源也属于清单。不要宣传“复制这个目录就完成备份”。Docker 镜像与 netns 不为目录整齐而迁移到 data_root。

### 权限与实例并发

初始化时按各服务实际 UID/GID 建立所需目录，不统一 chmod 777，也不递归 chown 整个仓库。敏感目录以最小访问权限创建，备份和报告避免明文凭据；失败日志只输出必要路径和诊断。

不同 project 必须有不同数据根、命名卷和测试 artifact 目录，但这不足以保证同宿主运行两个数据面。当前 WireGuard 固定 overlay、接口及部分防火墙约定，dsh 也有固定网络。第一阶段规定每台宿主机只有一个活跃 dataplane 栈；专用 E2E runner 串行运行，并预检冲突后拒绝启动。参数化这些宿主资源是独立能力，不在本次目录整理中假装完成。

### 操作语义

| 操作 | 数据语义 |
|---|---|
| up / deploy / restart | 使用同一实例和已有存储；部署不能悄悄换卷名或身份 |
| down | 停止实例服务，保留持久卷和文件；活跃场景资源是否存在必须明确显示 |
| campaign archive | 通过既有状态机回收该比赛资源，保留成绩和历史 |
| reset | 显式作用于一个实例的比赛数据与环境；不等于删除身份库、秘密、备份或所有卷 |
| E2E cleanup | 只处理该测试运行有证据归属的对象，保留诊断报告 |
| cache cleanup | 只处理可重建且未占用的缓存，不顺带删 workspace |

普通 reset 当前按 cf- 前缀清理所有 Sysbox topology 与 Docker 对象，不具备上述实例语义。改造需要先从目标实例数据库和可信资源记录建立精确集合，并复核实际目标；归属未知则失败并列出待处理对象，不能猜。空实例不得触发全宿主扫描删除。

第一阶段每个实例使用独立的 Sysbox 元数据/身份空间。若多个控制面共享同一 Sysbox 后端，仅凭相同 topology 名或本地数据库行不能证明独占归属；在具备可靠的所有权映射之前，对此部署拒绝自动 reset。Docker 原生 Compose 标签只覆盖静态服务，不能假定 Sysbox 动态创建的容器天然带有同一 project 标签。

## 6. 备份、迁移与恢复

现有 `make backup-db` 只覆盖平台 PostgreSQL；保留其名称与含义，不伪装成全平台备份。完整备份设计应包括平台 DB、Sysbox DB、必要的 workspace/identity、受保护配置和选定观测数据，以及一份无秘密的版本/挂载/校验摘要清单。

本轮采用维护窗口一致性策略，不承诺热备：阻止新控制面写入并暂停相关 worker/agent 写入后，获取两个库的逻辑备份与相关文件快照；采集链路是否暂停和对应时间窗写入清单。分别 pg_dump 两个活跃数据库不能自动称为跨库一致快照。

迁移步骤：

1. 只读清点实际挂载、卷名、实例身份、路径和运行对象；确认旧路径是否含活跃工作区。
2. 备份并验证可读；在维护窗口停止相关写入，保留两端恢复材料。
3. 复制 Sysbox home 与必要文件，保留权限、属主和链接语义；不改变数据库卷名、主密钥、WG 私钥或 Agent 身份。
4. 用新绝对路径解析配置，核对挂载来源和目标，启动并检查身份、数据库、场景查询与接入恢复。
5. 新位置验证通过前保留旧位置；清理旧副本是单独操作。若新实例已接受写入，不能简单切回旧副本，必须按恢复窗口处理新数据。

恢复演练应在独立、受控宿主验证数据与授权，不把克隆的活跃租约恢复到生产数据面。数据库恢复、文件恢复和演练环境重建是不同验收项；不承诺恢复正在运行的容器内存。

## 7. 架构问题清单与证据

优先级针对当前单宿主、单控制面部署。P0 = 相关危险操作/共享宿主使用前先解决；P1 = 本轮交付收尾；P2 = 按需求增量改进。静态问题不等于已经发生生产事故。

| ID | 优先级 / 证据 | 问题 | 最小处置与验收 |
|---|---|---|---|
| A01 | P1 / 静态确定 | 基础 Compose 与 E2E 独立服务清单并存；harness 没用新 env 文件 | 基础 + overlay；验最终解析挂载、端口、build/entrypoint，并重跑真实 E2E |
| A02 | P0（reset/共享宿主前） / 静态确定 | scripts/cleanup.py 全局 cf- 清理；硬编码 env/Compose 与 DB 查询实例选择可能不同 | 实例上下文贯穿全部调用；精确资源集合；decoy 存活、未知归属拒删、部分失败保留记录 |
| A03 | P1 / 静态确定 | deploy 内含运行状态，Python 与 Compose 的相对 DATA_DIR 基准不统一 | 单一绝对路径解析；旧配置检测；迁移保留身份与权限 |
| A04 | P1 / 静态确定 | 无 profile 的 sysbox-api 仍挂 Docker socket；现有“无特权”测试仅检查 privileged/cap/devices/host namespaces | 改称“无显式 Linux 特权”并注明 socket 依赖；无 Docker 访问的控制面部署需外部 Sysbox URL，不能只关闭 dataplane 就宣称做到 |
| A05 | P1（同宿主多栈前） / 静态确定 | project 隔离没有覆盖固定 WG overlay/interface、dsh 网络和宿主防火墙 | 第一阶段独占数据面和冲突预检；真实并行能力单独设计 |
| A06 | P1 / 静态确定 + 外部未复验 | 部分端口参数化，但 dshInputIsolationRules 仍写死目标端口和网段；Sysbox/遥测端口有对外发布默认 | 部署预检限制未经验证的组合；收敛服务间 DNS 与发布地址，改端口必须同时验证真实隔离，不能只测字符串 |
| A07 | P1 / 静态确定 | backup-db 范围不足，没有本轮证据证明完整恢复；身份和数据散布多个介质 | 备份清单、维护窗口一致性、独立恢复演练；默认更新保留卷身份 |
| A08 | P1（长期运行前） / 静态确定 | obs 持续追加文件，无轮转；Loki push 失败丢查询副本；取流脚本 stderr 在 Compose 被隐藏 | 先补磁盘/取流/丢批可见性和有界保留；明确查询缺口；可靠重放按历史观测需求另做 |
| A09 | P1（L3 交付前） / 既有审查，未重查外部来源 | F06b 两个 L3 场景镜像缺少供给来源 | 贡献者交付可重建配方或制品；Sysbox OCI preflight 属跨仓库事项；平台不另建镜像状态系统 |
| A10 | P2 / 静态确定 | HTTP 端口暴露 postgres DTO；计分应用层薄而事务中承载规则 | 有相关 feature 变更时局部抽读模型；保留事务边界，动态计分不混入此次改造 |
| A11 | P1（运维验收） / 静态确定 | /health 只说明进程存活，make health 不等于场景/接入可用；telemetry 不在现有完整比赛 E2E 清单中 | 分开 liveness、控制面 readiness、依赖/能力诊断和比赛 smoke；观测启用时独立端到端验收 |
| A12 | P1（构建前） / 静态配置风险，未检查本地秘密内容 | 根 .dockerignore 只排除 .env；Go Dockerfile COPY . .，.env.dsh 等本地配置未被这条规则覆盖 | 最小构建输入或完整秘密排除；用假秘密 sentinel 验证上下文，不能通过打印真实配置检查 |
| A13 | P2 / 静态确定 | 历史进展段落仍有已过时“未验收”；本地 AGENTS 指向另一项目 | 新文档明确基线/状态；只更新当前索引和相关旧状态，历史验收记录保留时间；本地 AGENTS 不计生产缺陷 |

来源定位：

- A01/A04：`deploy/compose.yaml`、`tests/e2e/compose.yaml`、`tests/e2e/harness/stack.py`、`tests/python/test_stack_parity.py`。
- A02/A03：`scripts/cleanup.py`、`scripts/cyberfield.py`、`scripts/lib.py`、`Makefile`。
- A05/A06：`cmd/cyberfield-wg/main.go`、`cmd/cyberfield-wg/device.go`、`tests/e2e/harness/stack.py`、`.env.example`。
- A07：`Makefile` 的 backup-db 与 `deploy/compose.yaml` 的持久挂载。
- A08：`cmd/cyberfield-obs/main.go` 的 flush/append、`deploy/cyberfield/tetragon-stream.sh` 与 Compose pipeline。
- A09：`docs/archive/reviews/repository-review.md` F06b、`docs/archive/design/scenario-artifacts.md`；本轮不将旧文档外部镜像结论扩大为全局不可获得事实。
- A10/A11：`internal/adapter/httpapi/ports.go`、`handlers.go`、`internal/adapter/postgres/scoring_store.go`。
- A12：根 `.dockerignore`、`deploy/cyberfield/Dockerfile`；嵌套 `.dockerignore` 不应被误认为根构建上下文已有完整保护，验收必须验证实际行为。

## 8. 不扩大的范围

- 不拆微服务，不引入消息队列、Kubernetes、OTel 或对象存储作为本轮前提。
- 单控制面约束继续有效；多 API 副本需要真正的租约/协调设计，不能靠 Compose replicas 扩容。
- 不把 Docker socket 的只读挂载标记当作 API 级最小权限证明；收缩宿主能力需要明确操作清单和真实验证。
- 不把场景镜像供给变成第二个 CyberField 制品平台。
- 不把已有固定分规则改成动态分，不改已发布数据库迁移。
- 不删除正在使用的历史路径，不全局 Docker prune，不在共享比赛宿主运行破坏性演练。

## 9. 完成标准与交付边界

本次交付为本设计和 [分阶段计划](../plans/2026-09-30-code-organization-and-runtime.md)，没有实施服务、数据或代码迁移。实施完成必须满足：

1. 平台/E2E 使用同一基础服务定义，测试证明最终配置没有生产路径或凭据泄漏。
2. 所有运维入口使用一致实例上下文；清理不碰 decoy 或未知归属对象。
3. deploy 不再默认生成状态；现有用户有可验证迁移和回滚路径。
4. 权限能力和单数据面限制准确展示，不把 profile 名当成隔离证明。
5. 数据备份/恢复、观测保留和核心比赛 E2E 各有独立结果，不互相代替。
6. 旧 R1/R2 验收用例继续通过，并补管理网段、配置变更后的隔离与部署一致性验收。
