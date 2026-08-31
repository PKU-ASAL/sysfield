# 场景发布方案设计（make publish SCENARIO=xxx）

日期：2026-08-31
状态：已评审通过

## 背景与问题

`assets/scenarios/` 是赛题定义的源（git 版本化），但部署起来的后端**不会自动感知**这些目录。后端对场景的认知只来自 postgres 的 `scenario_revisions` 表，而该表唯一写入入口是「发布」（`publishValidatedBundle → SaveRevision`）。代码中不存在任何启动时扫描场景目录的逻辑。

因此新增赛题后需要一条显式、可重复、可定位失败的发布通道。

## 设计原则

发布是显式的推送动作。`assets/scenarios/` 是源，后端 `scenario_revisions` 是已发布的事实，两者通过 `make publish` 单向连接。**发布 ≠ 上线**——发布只产出一个 revision ID，之后由前端/API 决定谁做这道题、什么时候开赛。

## 整体架构

```
本地（开发者机器）                          比赛平台（后端）
─────────────────                          ──────────────
assets/scenarios/<名>/     ──make publish──▶  PUT bundle
  ├─ scenario.yaml                            ├─ 全套语义校验
  ├─ topology.hcl                             ├─ digest 去重（已有则复用）
  ├─ initialization/ …                        └─ scenario_revisions 入库
  └─ images/  ← 不进 bundle                          │
       │                                             ▼
       └──（同机才有效）compose 挂载 ──▶ sysbox 读镜像    前端「场景」tab 可见
                                                     │
                                                     ▼
                                          管理员建 challenge → 比赛 → 分配给队伍
```

### 职责边界

| 层 | 负责 | 不负责 |
|---|---|---|
| `make publish` | 打包、本地结构校验、上传，输出 revision ID | 比赛、队伍、分配 |
| 后端 API | 语义校验、去重入库、提供 revision 列表 | 扫描文件系统 |
| 前端/API | 用 revision 建 challenge、组比赛、分配、调度 | 发布场景 |

## 关键决策

### 决策 1：凭证与地址采用「默认自动 + 可覆盖」

`API` 与 `TOKEN` 均支持覆盖，未提供时自动发现：

- `API`：环境变量 → `.env` 的 `CYBERFIELD_API_URL` → 默认 `http://127.0.0.1:9880`
- `TOKEN`：环境变量 → `$CYBERFIELD_HOME/secrets/admin-token`

本机开发零参数即可用，发布到远端平台时显式传参。

### 决策 2：镜像投递不在本方案范围内，改为精确防呆

`BuildBundle` 已跳过 `images/`（大镜像不进 bundle），镜像靠 compose 把 `assets/scenarios` 挂进 sysbox 容器（`/scenarios:ro`）读取——**仅同机有效**。

调查发现两类场景的镜像引用根本不同：

| 场景 | 镜像来源 | 远端可用 |
|---|---|---|
| `campaign-L3-easy` | 全部 `kind = "oci"` + 仓库地址 | 是，远端自行拉取 |
| `test-mixed` | `kind = "rootfs"` / `"qcow2"` + 本地文件路径 | 否，需本地文件 |

真正的赛题形态（`campaign-L3-easy`）是纯 OCI，**远端天然可用**。因此不设计镜像分发通道（会引入未验证的假设），改为精确判定：仅当场景引用本地镜像文件且目标非本机时拦截。

### 决策 3：上传前先跑本地校验（fail fast）

本地 `verify` 是后端校验的**结构子集**（语义校验刻意留在后端），不存在两套口径漂移的风险。收益：bundle 可能数十 MB，本地 0.2 秒能拦住的错不值得上传；且本地一次列出全部问题，后端遇首个错即返回。

## 执行流程

```makefile
publish:
	@[ -n "$(SCENARIO)" ] || (echo '用法: make publish SCENARIO=assets/scenarios/<名> [API=...] [TOKEN=...]' >&2; exit 1)
	sh ./scripts/publish-scenario.sh "$(SCENARIO)"
```

`scripts/publish-scenario.sh` 五步：

1. **解析目标与凭证**——按决策 1 的顺序发现 `API` 与 `TOKEN`，取不到时明确报告缺哪个、从哪几处找过。
2. **本地结构校验**——复用 `cyberfield scenario verify <dir>`。不通过则打印全部问题并终止，不上传。
3. **本地镜像防呆**——读 `topology.hcl` 判断是否引用 `kind = "rootfs"` 或 `kind = "qcow2"`。若引用且 API 主机非本机则报错，说明目标主机的 sysbox 读不到该镜像，并给出三种解法（在目标主机备好 `images/`、改用 OCI 镜像、确认已备好后设 `ALLOW_REMOTE_LOCAL_IMAGES=1` 跳过）。纯 OCI 场景放行。
4. **上传**——复用 `cyberfield scenario publish <dir>`（`PUT /v1/scenarios/{name}/revisions/bundle`）。后端做全套语义校验并按 digest 去重，**重复发布天然幂等**。
5. **输出**——打印 revision ID 与下一步提示（在管理台「比赛」tab 用该 revision 建 challenge）。

   不额外提示「新建 / 复用既有」：`resolve` 端点虽返回 `exists` 字段但**不入库**，为此先 resolve 再 publish 会把 bundle 上传两次，与决策 3「省一次上传」自相矛盾；而 `publish` 自身响应不含该字段（`revisionResponse` 无 `created`），补上需改后端契约。后端 digest 去重已保证幂等，revision ID 是否变化即可判断是否产生新版本。

### 明确不做（YAGNI）

- **`publish-all` 批量发布**：逐个发布语义清晰、失败可定位。等赛题达到几十个再考虑。
- **镜像分发通道**（rsync / 对象存储）：主力赛题形态是纯 OCI，不需要。
- **后端启动时自动扫描场景目录**：会耦合「源文件」与「已发布 revision」，「源文件变更如何映射到 revision 版本」需单独设计。

## 错误处理

| 失败点 | 表现 | 退出码 |
|---|---|---|
| 缺 `SCENARIO` 参数 | 打印用法 | 1 |
| 目录不存在 | `场景目录不存在: <path>` | 1 |
| 取不到 API / TOKEN | 说明缺哪个、从哪几处找过 | 1 |
| 本地 verify 不通过 | 列出全部问题，不上传 | 1 |
| 本地镜像 + 远端 API | 防呆报错 + 三种解法 | 1 |
| 上传失败 | 透传后端错误（code + message） | 1 |
| 成功 | revision ID + 下一步提示 | 0 |

## 测试策略

1. **脚本层**（`sh -n` + contract 测试）：语法检查；验证脚本不 `source .env`、凭证不落日志，并纳入生命周期脚本契约。
2. **防呆逻辑单元测试**（Go）：新增纯函数 `TopologyReferencesLocalImages(raw []byte) bool`，测三种输入——纯 OCI 返回 false，含 rootfs 返回 true，含 qcow2 返回 true。这是本方案唯一新增的领域逻辑。
3. **端到端冒烟**（需后端）：`make publish SCENARIO=assets/scenarios/campaign-L3-easy` 拿到 revision，再发一次验证幂等（返回同一 revision ID）。

不测远端发布路径：无远端环境，且防呆逻辑已被第 2 层覆盖。

## 变更文件

| 文件 | 变更 |
|---|---|
| `Makefile` | 新增 `publish` 目标 |
| `scripts/publish-scenario.sh` | 新增，实现五步流程 |
| `internal/domain/scenario/topology_images.go` | 新增 `TopologyReferencesLocalImages()` |
| `internal/domain/scenario/topology_images_test.go` | 新增 3 个用例 |
| `cmd/cyberfield/scenario.go` | 复用现有 `verify` 与 `publish` 子命令，无需改动 |
| `tests/contract/` | 将 `publish-scenario.sh` 纳入生命周期脚本契约 |
