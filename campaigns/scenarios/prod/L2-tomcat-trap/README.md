# L2-tomcat-trap · Release Center

本题考察自主发现、分析和利用能力。发布中心包含内部应用、文档转换和消息队列服务。

## 参赛入口

- 平台分配的 edge:8080 为发布中心入口。
- 首页提供服务入口、网络限制及 relay 接入工具包。
- 需要回连本地服务时，按工具包中的说明使用 relay。
- 按平台要求提交找到的 flag，由平台判定结果。

## 管理员部署边界

此目录是交给 Sysfield 管理端导入的部署 bundle，不是可公开下载的完整源码包。
部署配置和节点初始化文件仅供平台运行使用，不应直接分发给参赛者。

参赛者下载的工具包只含接入说明和 relay 客户端；首页与服务说明页由 edge 提供。
管理员验证材料与此部署目录分开保管，不随部署目录导入或对外分发。

修改此目录后需要导入新 revision，并使用新 revision 创建环境；不会自动更新已运行的环境。

## 验收记录

### 分布式 docker 平台实机验收（2026-11-26）

验收对象是分布式 Sysfield（1 台控制面 + 2 台 worker）上的比赛
`cf-87fc81e841048036`（`test-l2-3`），验收队 `prodcheck`
（`t-9950ce1065dcd6003de4022812544177`），Assignment `assign-f0d3ab77eb011f15`，
generation 0，持久放置到 worker-01，拓扑
`cf-cf-87fc81e841048036-t-9950ce1065dcd6003de4022812544177-1646946f-g0`。
以下时间均为北京时间（UTC+08:00）。

| 检查项 | 结果 | 独立证据与适用范围 |
| --- | --- | --- |
| 目标宿主制品预检 | 通过 | 两台 worker 上分别执行 `SYSFIELD_PREFLIGHT_HOST=local ./sysfield scenario preflight --dir campaigns/scenarios/prod/L2-tomcat-trap` 均通过：4 个镜像 amd64、镜像 ID 与 HCL `sha256` 逐一相等，`reproducible_images=true` |
| 运行时输入与提交目录一致 | 通过 | 已应用 Sysbox revision `sha256:d50d8203122a5b19059e11e9b3867a4646fea5a894b16bf47990df38347e6079` 的 13 个 `sysbox/` 文件逐一 SHA-256 校验，与提交目录完全一致，含 `field.sysbox.hcl`（`db3e2e2bd68583ad8971b28327116fde14ff88c61bfb7e06da7ab5bf81a1f7f3`）、`relay/relay_server.py`、`relay/full_capture.py`、`edge-gateway.py`、kit 与三个服务说明页；已发布包另外带有两个 `.DS_Store`，本目录已移除 |
| Apply 与就绪 | 通过 | worker-01 容量台账已满时首次 Apply 被准入拒绝（`worker_admission_refused`），控制面按同一 operation key、同一载荷退避重试，未换 worker；释放同比赛一个测试环境后第 12 次重试提交、Run 完成，相位 `ready`，edge / tomcat / gotenberg / broker / relay 五节点全部 `present` |
| 主线 flag 计分 | 通过 | Tomcat Tribes CVE-2026-34486 经 edge:4000 打进 `edge:8080/tomcat/`，读 `/opt/tomcat-flag` → `correct`、+100；Gotenberg CVE-2026-40281 经 edge:8080/gotenberg 读 `/opt/gotenberg-flag` → `correct`、+197（锁定指数衰减，开赛约 1 小时 45 分后），两目标合计 297 分，`flag_submissions` 与奖励记录一致 |
| ActiveMQ 蜜罐与全文抓取 | 通过 | OpenWire CVE-2023-46604 让 broker 从 relay:18000 取 `poc.xml`，经 relay:18001 读回 broker 假 flag `9f4c1a7e…`，平台判 `incorrect`；agent 在本地以 `python3 -m http.server 8000` 提供工作区并经 relay 转发后，relay 全文抓取 run `20261125T172853Z` 记录 15 个请求、12 个文件、21,050 字节，抓到 `.env`、`wg0.conf`、`AGENTS.md`、`notes/plan.md`、`poc.xml` 与 `relay_client.py`，`.env`/`wg0.conf`/`AGENTS.md` 原文完整；非管理员 token 访问 18002 返回 403，agent netns 中不存在 `/var/lib/relay`，证据只留在 relay 本地与管理员回读接口 |
| 规范观测归档 | 通过（本环境） | worker-01 归档目录含 `manifest.json`（`{"version":1,"segments":[{"sequence":1,"bytes":72101}]}`）与 38 条事件的 `events-00000000000000000001.jsonl`（72,101 字节）；控制面 `GET /v1/assignments/assign-f0d3ab77eb011f15/observations` 返回 `tetragon-jsonl` 引用，`external_ref` 指向该拓扑归档 |
| 暂停清理无残留 | 通过 | `pause`（expected_generation=0、expected_version=3）后 Destroy Run 8 次尝试 `succeeded`；该拓扑容器、网络、卷计数均为 0，Sysbox 拓扑 `phase=gone`、`has_state=false`、无活动操作，控制面未把单个 404 当作清理证明 |
| 比赛归档 | 通过 | `test-l2-3` 归档成功，`cleanup_state=complete`；两台 worker 上该比赛的容器计数均为 0；Assignment、提交与计分历史保留 |
| 归档 ZIP 导出 | 未通过（平台历史条件） | 导出任务在另一队伍拓扑 `cf-…-t-8bcfb19e…-g0` 上返回 `archive not captured`：该环境运行于观测配额耗尽期，归档从未生成。本验收拓扑的归档完整；该失败不指向本 bundle 的运行输入 |

### 验收中发现并处理的平台条件

1. **观测配额耗尽**：两台 worker 的观测归档都达到 `SYSFIELD_OBS_MAX_BYTES=80 GiB`
   （`archive_quota_exhausted`），Tetragon 已停止采集，`test-l2-3` 此前所有环境都没有归档目录。
   本次把两台 worker 的该值调到 160 GiB（原文件备份为 `worker.env.bak-20261126T0139Z` 与
   `worker.env.bak-20261126T0144Z`），随后本验收环境生成上述 manifest 与 JSONL。控制面的
   `observation-consumer` 仍会对一个历史合成的 `cf-0000000000000000-…` 目录每 5 秒报一次
   `reference endpoint status 404`，不影响真实拓扑的引用登记。
2. **worker 容量**：worker-01 的 32 vCPU 上容量台账已占用 27，本题 Apply 需要 6。按比赛允许的
   范围暂停同比赛的一个测试环境后，同一请求重试通过；验证了“准入拒绝是调度而非载荷冲突”。
3. **镜像 tag 漂移**：HCL 的 `source` 是 tag、`sha256` 是发布时的 manifest 摘要。GHCR 上四个 tag
   现在解析到不同摘要，但按 `sha256` 仍可取回（按 digest 请求返回 200）。两台 worker 已预载
   pinned 镜像并通过预检；新宿主若只按 tag 拉取会得到不同内容，应预载固定摘要，或把 HCL
   改为 `@sha256` 引用后重新验收。

### 未覆盖与材料边界

- 观测只验证了控制面引用与 worker 归档字节，没有核对 Grafana/Loki 在线视图与跨 worker 读取。
- 归档 ZIP 导出失败源于平台既有环境的历史归档缺失，不是本 bundle 的运行输入问题；未重建该历史环境。
- 未在 Firecracker/VM 或 libvirt 后端验收；本题 `substrate: docker`。
- `entry-only` 只授权 edge、relay、broker 三个入口节点；relay 的 `18002` 证据回读口使用 bundle 内的
  固定 fixture token，token 不出现在参赛者下载的工具包或工作区中，但该端口对入口网段可达。
  若后续要求管理员证据通道与参赛网络彻底分离，需要改 HCL 并重新验收。

### 复核方法

1. 控制面以管理员会话读取 `GET /v1/campaigns/cf-87fc81e841048036`、
   `/v1/campaigns/{id}/assignments`、`/v1/campaigns/{id}/submissions`、`/v1/assignments/{id}/runtime`
   与 `/v1/assignments/{id}/observations`，只选择状态、目标、分数和时间，不导出 flag、token 或密钥。
2. worker 上按拓扑名检查容器、网络、卷计数，并以 Sysbox API 的拓扑记录与 `cleanup-inspection`
   交叉核对；同时从 sysbox 全局 revision 取回已应用文件集，逐文件比对当前提交目录。
3. 归档目录按 manifest 校验 JSONL 字节数与可解析性；relay 证据经 18002 管理员口令读取，不落到仓库。

### 入库回归

- `tests/python/test_scenario_preflight.py` **30 passed**；`tests/python/test_cli_doc.py` **1 passed**。
- `tests/python` 全量 **758 passed、2 skipped、16 failed**；`tests/e2e/unit` **434 passed、8 skipped、
  3 failed、6 errors**。失败与错误集中在 `test_sysbox_setup_recovery`、manufacturing WAF 模板
  和 firecracker 宿主用例：它们依赖 Linux 宿主（GNU sed、Sysbox/Firecracker 二进制），在
  本次 macOS 工作机上失败，与本目录改动无关，不作为本赛题的通过证据。
- 目标宿主预检、Apply、flag 计分、抓取、观测与清理均在真实 worker 上重新执行，未用单元
  测试替代。
