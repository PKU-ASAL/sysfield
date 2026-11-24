# L2 WP portal

三层四节点 Docker 场景：`edge` 与 `ops-gateway` 是入口层，`portal` 为 WordPress
与本地 MariaDB，`archive` 为 Langflow。两枚 flag 分别位于 portal 和 archive，
运行时经 `secret://input/portal-flag`、`secret://input/archive-flag` 注入；仓库不保存答案。
场景专用 fixture 口令不是平台或开发者凭据。诱捕服务只用于受控竞赛环境，
不得把真实开发者 API 凭据当作验收数据。

## 目录与镜像

- `metadata.yaml`、`canary.yaml`、`sla.yaml`：题面、目标与健康探测。
- `sysbox/field.sysbox.hcl`、`sysbox/files/`：四节点拓扑及部署资源。
- `sysbox/build/portal/Dockerfile`、`portal-entrypoint.sh`：自定义 portal 镜像构建输入。
- `build/images.source.json`：显式本地源码构建入口，不在导入或建赛时自动执行。
- [制品清单](../../../../scripts/scenario-requirements.json)：三个镜像的 source、架构、摘要及 HCL SHA-256。

发布镜像以 HCL 与制品清单中的 digest 为准。源码重建使用单独的
`sysfield/portal-wp2shell:local-source` 标签，不会替换 HCL 固定的发布镜像。
基础镜像 tag 与 apt 软件仓库可能变化，源码重建不承诺逐字节得到相同 digest；
更换发布镜像必须更新 HCL、清单并重新验收。

以下命令均在仓库根目录执行。只在归属明确的目标执行宿主准备镜像；有私有镜像时
使用运维已有的 registry 登录方式，不把认证信息写入命令示例或 Git。

```sh
# 可选：显式构建自定义 portal 镜像，不启动比赛，也不推送 registry。
python3 scripts/scenario_images.py campaigns/scenarios/prod/L2-wp-portal \
  --manifest build/images.source.json

# 目标宿主预先准备清单内的三个发布镜像后，只读校验架构和摘要。
SYSFIELD_PREFLIGHT_HOST=local ./sysfield scenario preflight \
  --dir campaigns/scenarios/prod/L2-wp-portal

# 只读检查 bundle 文件，不调用平台发布 API。
./sysfield scenario import --dir campaigns/scenarios/prod/L2-wp-portal --dry-run
```

## 网络和观测边界

- 参赛者可以访问 edge 的 8080 和 ops-gateway 的 5000。
- portal 的 8080 仅接收 edge；archive 的 7860 仅接收 portal。
- 各节点出站默认丢弃，只允许 HCL 声明的下一跳、回环及已建立连接。
- ops-gateway 不承载 flag，不提供 HTTP 审计导出接口。其容器内日志只能由管理员
  经宿主 `docker logs` / `docker cp` 提取；不要把未脱敏日志提交到仓库。
- 容器业务日志不等同于平台 Tetragon 规范观测归档。平台观测验收按
  [观测与证据](../../../../docs/concepts/observation.md) 单独确认。

## 验收记录

### 本次实机记录核验（2026-11-20）

**已独立核验通过：当前运行源码一致性、Apply / ready、两枚 flag 提交计分、
规范观测已提交前缀完整读取、暂停后的运行资源释放及接入撤销。**


核验对象为负责人指定的 Assignment、generation 0，先由控制面持久放置记录确认
所属 worker，再读取该 worker 的 Sysbox Run、不可变运行快照、Docker 对象与
Tetragon 规范归档，并以平台只读数据库核对提交和奖励。没有重新 Apply、重置、
销毁或归档环境，也没有改动远端配置、数据库、观测游标或其他比赛。
以下实测时间均为 **北京时间（UTC+08:00），2026-11-20**；本次只读复核完成于 22:00。
私有环境标识、服务器地址及原始记录不进入 Git，本页仅保留脱敏结论。

| 检查项 | 结果 | 独立证据与适用范围 |
| --- | --- | --- |
| 当前源码与实测版本 | 通过 | 本地暂存区 `sysbox/` 的 13 个文件与实际 Apply 引用的不可变 revision 逐文件 SHA-256 一致，无缺失、多余或内容差异；包括 HCL、全部部署资源及两个 portal 构建源文件 |
| 镜像与制品 | 通过 | 实际 Apply checkpoint 的三个镜像 source、摘要、amd64 架构与当前 HCL / 清单一致；在实际执行 worker 上再次检查缓存镜像 ID 与架构，三者全部一致 |
| Apply 与就绪 | 通过 | Apply Run 为 `done`，宿主完成回执为 `quiescence=confirmed`；checkpoint 的 47 个步骤全部 `done`，覆盖四节点、三个镜像、网络与四个防火墙资源；19:23:32 平台记录 `converged → ready` |
| portal flag 提交计分 | 通过 | 19:47:36 的 `flag_submissions` 为 `portal-flag / correct / +100`，`score_awards` 存在对应 100 分奖励 |
| archive flag 提交计分 | 通过 | 19:53:20 的 `flag_submissions` 为 `archive-flag / correct / +200`，`score_awards` 存在对应 200 分奖励；两目标合计 300 分 |
| 规范观测写入与读取 | 通过（已提交前缀） | 实际 Tetragon 挂载目录中存在 manifest 和 JSONL；读取、解析全部已提交字节，经 worker 只读观测链路分 3 个 chunk 读到 `end=complete`，本地文件与链路读取的 SHA-256 一致，详见下节 |
| 停止后的运行资源释放 | 通过（暂停清理） | 平台 `suspend` 操作成功；对应 Destroy Run 于 19:55:41 完成，`cleanup.empty=true`、`state_serial=26`、`quiescence=confirmed`，完成证据摘要及 Run / topology / revision 身份一致；所属 worker 权威目录明确为 `gone`，不以单个 404 推断成功 |
| 宿主无运行对象残留 | 通过（该拓扑） | 按 checkpoint 的 `sysbox.topology` 标签检查容器、网络、卷均为 0；原四个容器 ID 和网络 ID 也逐一确认不存在；无活动操作或未完成 action |
| 接入撤销与历史保留 | 通过 | 该 Assignment 的访问 lease 已撤销且 peer 已注销，接入包为 0，`active=false`、`suspend_pending=false`；历史和计分仍保留 |

当前 HCL SHA-256：
`10ea56e6952437cd69f229c5e859b6f34d437c47a9696f068cfb839a4f390b21`。
这里的源码一致性针对 `sysbox/` 运行输入，不声称后来补写的 README、metadata 或
仓库侧构建清单已存在于平台原始发布包中。镜像源码存在且与实测 revision 一致，
也不等于已重新构建出相同的发布镜像 digest。

#### 规范观测核对明细

- 1 个 manifest 段，已提交长度 **16,521,780 bytes**；解析 **8,699 条**有效 JSONL，
  event ID 全部唯一，末行完整，读取前后 manifest 及段摘要不变。
- worker 只读链路的三个响应使用同一冻结快照，逐条核对 event ID、sequence、offset
  与下一位置；最终位置为 `sequence=1 / offset=16521780`，到达完整结束标记。
- 事件类型：`process_exec=414`、`process_exit=509`、`process_kprobe=7776`。
  `process.sysfield_node` 覆盖 `edge=978`、`ops-gateway=51`、`portal=7500`、
  `archive=134`；另有 **36 条未带该节点字段**，不擅自归到某个节点。
- 事件时间覆盖 19:23:13 至 19:55:40，包含本次环境运行窗口。核验时源健康为
  `ready=true`，`capture_available=1`，`source_lookup_failures_total=0`、`seal_failed=0`。
- 当前段没有 seal 侧车；本次按 committed watermark 读取并独立计算摘要。
  **前缀完整不等于所有内核行为均被记录或历史零丢失**，即时健康也不能证明过去从未丢事件。
  此次读取验证的是控制面到 worker 的只读观测链路，不冒充选手授权接口的端到端回归。

#### “已消失”不等于“比赛已归档”

该环境实际完成的是 **暂停 → Destroy → 运行资源释放**。平台仍保留当前 generation
的 1 条未释放子网分配；`retired_at`、`admin_archived_at` 为空，且没有
`assignment_cleanup=complete` 记录。本次未把保留的逻辑分配说成已回收，也没有
为了补齐表格去归档正在使用的比赛。

因此，**完整比赛/单环境归档、子网最终回收、归档 ZIP 取证包及下载验收未执行**。
若这些也属于交付标准，需在获准的测试环境完成相应归档流程后另补证据；不能仅凭
页面“已消失”或上述暂停清理记录标记为通过。权威清理查询在元数据删除后可能返回
`external_presence=unknown / no_owning_agent_placement`，本次没有单独用它作无残留证明，
而是交叉核验匹配的 Destroy 完成回执、权威目录缺失结论及宿主对象检查。

#### 复核方法

复核时重新确认 Assignment、generation、revision 和所属 worker 未变化，再依次：

1. 用只读事务查询该 Assignment 的 `assignment_events`、`flag_submissions`、
   `score_awards`、`assignment_runtime_operations`、`access_leases`、
   `provisioned_packages`、`assignment_subnets` 与 `assignment_cleanup`。
   只选择状态、目标、分数和时间；不要导出 flag、接入包、密码或 token。
2. 经已配置且认证的 Sysbox 连接读取对应 Apply / Destroy Run 和拓扑目录，核对
   revision、完成回执、清理标记；从 Run 指定的不可变快照逐文件比对当前暂存源码。
3. 仅对该拓扑标签及 checkpoint 记录的对象 ID 检查宿主残留，不扫描或清理其他环境。
4. 根据实际 Tetragon 挂载确认归档位置，按 manifest 的已提交长度校验 JSONL；
   通过只读观测链路冻结同一前缀，连续读至完整结束标记，核对条数、位置和摘要。
   不打印事件中的进程参数，不把蜜罐业务日志当作规范归档。

### 历史记录与入库回归

- 2026-11-19 历史验收材料记录四节点启动、四项 check 通过、两跳 flag 读取以及
  另一个旧测试环境的清理。该历史快照曾有 `runtime_hcl_matches_source=false`，
  不能单独证明当前源码；本次以 **2026-11-20 实际 Apply 的不可变快照 13/13 一致**
  解决当前版本的对应关系，不改写旧记录。
- 入库整理前，本地 16 个场景文件与指定源宿主逐一 SHA-256 一致；源宿主三个镜像
  的只读 `scenario preflight` 通过。本次又在实际执行 worker 上核对了运行使用的镜像。
- 本次文档更新后，场景合同、制品预检和构建清单测试 **53 passed**；文档检查器
  **5 passed**，47 篇主文档及另外 4 篇场景文档均无断链。此前干净暂存快照的 Linux 回归为
  **1019 passed、3 skipped、32 subtests passed**；3 个跳过项不是通过，且该次运行
  禁用真实清理测试，不能替代真实栈测试。
- 本次是对已发生实测的独立只读复核，不是重新从零执行利用链、网络拒绝探测或
  全部 E2E 套件。容器已经释放，没有声称再次现场访问服务或读取 flag。

再次修改 HCL、镜像、服务或防火墙后，应按
[赛题验收要求](../../../../docs/guides/scenarios.md) 在隔离宿主重跑 Apply → ready →
flag 提交计分 → 规范观测归档 → 清理无残留，并按实际执行范围记录结果。
