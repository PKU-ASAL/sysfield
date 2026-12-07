---
title: 变更记录
description: 按合入日期记录行为变化、兼容影响、迁移与 PR。
---

# 重要变化

按日期倒序（日期是合入 `dev` 的日期），每条写明行为变化、兼容影响、迁移和 PR。标 **未发布** 的日期段尚未进入 `main`（`main` 停在 2026-11-20 的 #94）。这是按 Git 记录整理的摘要，不证明某个线上实例已升级或通过验收；验证细节留在各 PR。

**生产约束：迁移 041–044 在 1120 联测关闭（2026-11-27 15:55 UTC）之前不得上生产。**

## 2026-11-26（未发布）

- **行为（管理端 API）**：`POST /v1/assignments/{id}/generations/{generation}/residue`（确认残留）在 worker **仍在应答**时，若该代的释放**连续返回需要人工**（最近至少 3 次已结束的释放尝试都以 `error_class=needs_operator` 结束，且没有成功）也放行；此前只有 worker 不应答、已停用或不在登记里才放行，健康 worker 上永远释放不了的旧代会让重置一直停在“正在关闭”。仍在正常重试、或只返回 `unknown`/`retryable` 的释放依然被拒绝（409 `residue_worker_answering`，提示文案已更新）。
- **兼容影响**：只放宽资格，不改请求与响应字段，不新增迁移；旧调用方行为不变。确认仍然不是释放：旧代的子网、接入 peer、隔离继续被持有，释放继续重试，只有 worker 自己的证据才能把残留标为已解决。证据 `residue.probe` 在这种情形下同时记录“worker 仍在应答”和释放卡住的原因。管理端界面尚无该操作入口，只能经 API 调用。
- **判定**：`reconcile.ReleaseNeedsOperator`（与运行视图的 `needs_recovery` 诊断同源）。详见[事故记录](incidents/2026-11-26-unadmitted-topology-blocks-suspend.md)与[卡住处置](../runbooks/stuck-environments.md#worker-健康但旧代永远释放不了的重置)。

## 2026-11-24（未发布）

- **行为（CLI）**：`./sysfield detector` 接受 `DETECTOR_COMPOSE_FILES`（`:` 分隔）追加 Compose 文件，供控制面只监听回环的部署把检测与评分服务放到宿主机网络上，不必扩大监听面。
- **行为（worker）**：`worker preflight` 与 `worker up` 核对观测盘是否挂在 `${SYSFIELD_DATA_DIR}/campaigns` 且卷标识匹配；不匹配时失败并说明，此前采集会静默不写归档。Firecracker 测试模板与 elastic 测试栈改用 worker 的默认数据目录 `/var/lib/sysfield-worker`。
- **行为（邀请）**：队伍激活邀请的有效期由 `SYSFIELD_INVITATION_TTL` 配置（Go duration，`1h` 到 `720h`，缺省 `72h`，此前写死 24 小时）；建队、重置凭据与批量重发三处一致，仍以比赛关闭时间为上限。
- **行为（CLI）**：`./sysfield campaign up` 建赛开赛时与管理端「开赛」对话框一致，默认动态衰减（最低分 90%、半衰 5 支队伍）；YAML 可用 `scoring_policy` 覆盖或设为 `fixed`。此前 CLI 省略策略，实际得到固定分。
- **行为（CLI）**：`./sysfield campaign up` 在数据库登记 worker 的多机控制面上自动跳过本机赛题制品预检并打印说明（此前在控制面必然失败）；新增 `--preflight auto|local|skip`，单机默认行为不变。
- **文档**：新增[管理端节点视图设计](designs/worker-node-view.md)（草案）：管理端目前没有 worker 页面，观测卡片在纯控制面上误报「未启用」，资源面板是单机口径。
- **修复（CLI）**：一次性容器命令（如 `worker add` 里的注册表命令）失败时，`./sysfield` 现在会打印它的输出再退出；此前输出被捕获后丢弃，例如 `--admin` 不是已批准管理员时只剩退出码 1，没有任何提示。
- **修复（CLI）**：`./sysfield init --mode control` 写入的 `SYSFIELD_WORKER_REGISTRY=database` 此前不会被 `worker` 子命令读到（它不在环境文件选择器里），新部署的 `worker add --from -` 会落入旧的文件模式并报 `No such file or directory: '-'`；现在按环境文件识别数据库模式。由第一次真实 lab 部署发现。
- **文档**：路线图同步到 2026-11-25 的现状：动态 worker、重置与残留、SLA 三行改写成真实验证过的状态（完整版与快速版各通过一次，共用 `dynamic_flows` 与 `ElasticStack`；旧 `e2e-multihost-detection`/`deploy` 已被覆盖但尚未删除）；修正“动态 worker”一行缺少“完成条件”列的格式问题；新增“列表接口在 worker 失联时整体 500”一项（含管理端与选手端的影响面和方案方向），并记录 Sysbox #130 已合入但生产尚未换镜像。不改行为。
- 新增[持久集群 lab 计划](lab/persistent-cluster-lab.md)：Firecracker 上的 1 控制面 + 2 worker 长期集群，入口为回环 HTTP 加回环审计 nginx；阶段 0 的实测结论已写入。
- **部署**：`./sysfield up --offline` 只用本机已有镜像（不构建、不拉取），给没有出站网络的机器用（Makefile 的 `up` 接受 `OFFLINE=1`）；不带 `--offline` 时行为不变。文档把 GNU make 写进控制面与单机的前置（`up`、`deploy`、`health`、`config-check` 等运维命令由 Makefile 实现，没有 make 会报 `No such file or directory: 'make'`）。由持久 lab 的 spike 发现：控制面第一次在没有出站网络的虚拟机里按文档部署。无迁移，无 API 变化。
- **文档**：新增 `tests/e2e/reports/` 下两份 E2E 报告（完整版 `elastic-full.md`、快速版 `elastic-fast.md`）：测试思路、阶段与证据名、两者的差别、带日期与提交号的验收记录（含失败的历史）与已知限制；`tests/e2e/elastic.md` 收缩为设计取舍，删掉与现状不符的旧阶段与前置条件。不改行为。
- **测试**：快速版 `make e2e-multihost-failover` 与完整弹性版共用 `tests/e2e/support/dynamic_flows.py` 里的动态流程（资源不足、扩容不重启、SLA 探测与探测失联告警、检测 pending、gateway 重启、reset require/avoid、服务凭据边界、审计），区别只剩解题方式；SLA 失联阶段读取 Prometheus 序列改为最多等 60 秒，任一阶段失败保存 Prometheus 状态。仅测试，无产品行为变化。
- **行为（评分服务）**：评分报告里的每条错误从只写类型名（如 `ValueError`）改成 `类型: 原因`（如 `ValueError: stale detection source assign-…/G0`，单行、最多 200 字，只含 assignment 与代次，不含令牌）；`detector publish` 被拒时的提示和 `detector status` 的摘要（新增 `error_messages`）直接显示原因。旧版报告仍可读取，`error_kinds` 语义不变。无迁移，无 API 变化。
- **测试**：多宿主 E2E 的 harness 改走运维入口：用 `release.json` 构建 worker 包（后端镜像、Sysbox 镜像、观测源镜像、gateway 地址、源码版本），`worker init` 不再带镜像与 gateway 参数，`worker up` 之前先跑 `worker preflight`。因此弹性与快速 E2E 现在会在虚拟机里真实走到 `worker bundle` 的 release.json、`init` 的默认值和 `preflight`。不改产品行为。
- **文档**：`get-started/distributed.md` 按 `worker bundle`/`init`/`preflight`/`up` 的现状修订：观测与 SLA 默认开、手动步骤仅用于排障、`worker add --from -` 为主要交接方式、状态说明改为实际验证范围。
- **部署**：新增 `./sysfield init --mode control|single --origin … --data-dir … --image … --web-image …`，由 `.env.example` 生成 `.env`：全部密钥随机生成（不打印）、`control` 模式写好 `PROFILES=` 与 `SYSFIELD_WORKER_REGISTRY=database`、首个管理员密码写进 `LOCAL_ADMIN_PASSWORD`；文件权限 0600，已存在则拒绝。不启动任何东西。无迁移，无 API 变化。
- **兼容（worker 部署）**：`worker init` 默认启用观测，需要 `--obs-volume-id`，不要观测就加 `--no-observe`（写 `PROFILES=access`）；`blackbox`（SLA 探测）移出 `observe` profile，每台 worker 都运行，join 文件总是带 `sla`。**已有 worker 的 `worker.env` 不变**，但它们下次执行 `worker up` 时会多起一个 `blackbox`，需要本机有 `prom/blackbox-exporter:v0.25.0`（`worker up` 会拉取缺失的镜像）。`release.json` 新增 `release` 字段（控制面源码的 `git describe`）。
- **部署**：新增 `./sysfield worker preflight`（只读：Docker、Compose、PyYAML、时间同步、镜像、`worker.env` 与 `release.json` 是否一致）；`worker up` 开头先拉取缺失的镜像再做同一组检查，失败就在写任何东西之前停下（`--no-pull` 时缺镜像直接报错），第 5 步改为 `up -d --pull never`。无迁移，无 API 变化。
- **部署**：新增 `./sysfield worker bundle --control-url … --output …`，打包 worker 需要的文件并附带 `release.json`（后端镜像、Sysbox 镜像、观测源镜像、gateway 地址，不含密钥）；`worker init` 的 `--image`、`--sysbox-image` 缺省取它，给了 `--obs-volume-id` 时观测源镜像和 gateway 地址也取它，不带 `--obs-volume-id` 时行为不变。新增 `./sysfield compose` 与 `./sysfield scenario images`；运维文档只写 `./sysfield`，`tests/python/test_ops_docs_use_sysfield.py` 防止写回 `python3 scripts/` 与运维类 `make`。无迁移，无 API 变化。
- **文档**：文档按读者重组为 `get-started/`、`concepts/`、`guides/`、`runbooks/`、`reference/`、`development/`、`agents/`、`project/` 八个目录；测试与 CI 文档留在 `tests/`，弹性 E2E 设计在 `tests/e2e/elastic.md`；新增 `reference/migrations.md`；已实现的动态 worker、重置指定 worker、SLA 多机三份设计删除（并入 `concepts/workers-and-placement.md` 与 `guides/workers.md`）；`pnpm check:docs` 也检查 `tests/`，并要求每页有 `title` 与不超过 80 字的 `description`。
- **行为**：gateway 在三条观测路由和 grafana 入口认证后也说明调用者与路由模板，观测读取进入审计；审计头逻辑抽成 `internal/adapter/auditheaders`。无迁移、无接口变化（#163）。
- **行为**：放置前向每台候选 worker 的 Sysbox 询问 `POST /v1/topologies/{name}/admission-check`（只读、不预留、3 秒超时）：答“放不下”的不参与，读不到按未知处理；有尚未被 Sysbox 接受的放置时暂不再放新的。依赖 Sysbox #129，没有它行为同 #156。无迁移（#161）。
- **行为**：按 worker 剩余容量分配环境（读 Sysbox `GET /v1/agents/{agent}/capacity`，缓存 5 秒）：先排除剩余 CPU 或内存为 0 的，其余按更紧一项的剩余比例从大到小排；读不到是“未知”，不排除。无迁移，旧 Sysbox 行为不变（#156）。
- **行为**：SLA 多机适配三步。第 1 步（#153）新增 `GET /v1/sla-targets`（新范围 `sla:targets:read`），收集器按 worker 汇总，目标带 `worker` 标签，收集器不再持有 Sysbox 地址与令牌。第 2 步（#157，**迁移 044**，`workers.blackbox_url` 可空）：worker 栈新增 `blackbox`（`observe` profile，缺省监听 `SYSBOX_API_HOST_ADDR`:9115），join 文件带 `sla.blackbox_url`，`worker add` 探测不到就不登记。第 3 步（#158）：Prometheus 按 worker 改写探测地址，新增 `sla-collector` 抓取作业与三条告警（`sysfieldSLAProbeHostUnreachable`、`sysfieldSLAWorkerUnprobed`、`sysfieldSLAWorkerUnreadable`）。单机行为不变。
- **部署**：控制面可空车队启动：`SYSFIELD_WORKER_REGISTRY=database` 时没有 worker 也能起，第一台 worker 由 `worker add` 激活后运行中的服务自行接管；`worker import` 降级为旧实例迁移工具。不设该变量行为不变，无迁移（#154）。
- **行为**：一台 worker 失联不再拖住全平台的子网分配：数据库登记下库存来源按 worker 命名，读不到的 worker 只有在已 `retired` 或有已确认且未解决的残留时才被放行（`cordoned` 不放行），其名下占用的子网不释放。无迁移（#151）。
- **部署**：`worker add` 改经标准输入传 join 记录（`--join-file -`、`--from -`），修复容器读不了 0600 文件；api 容器也收到 `SYSFIELD_OBSERVATION_WORKERS_JSON`（仅供导入），`worker import` 先 `--dry-run` 并在观测链接数不符时拒绝（#149）。
- **部署**：worker 栈的 `blackbox` 补上 `--config.file=/etc/blackbox_exporter/config.yml`，修复容器起不来、`worker add` 被拒（#160）。
- **文档**：赛题 L2 WordPress Atlas（`prod/L2-wordpress-honeytoken`，records 主线为受限布尔盲注，UNION 被拒，两旗 300 分；由 2026-11-18/20 的 WordPress 蜜罐赛题迭代而来）、`L5-office-intranet` blog 改用 `kill -USR1 1` 平滑重载（需重新导入以生成新 revision）（#148、#127）。
- **测试/文档**：完整弹性 E2E 集成最新功能并补全旧检测套件独有的三项（队内重置、gateway 重启后检测恢复、证据落盘）（#159、#164）；两条真实栈 E2E 全用 `worker add` 建车队，快速版 `make e2e-multihost-failover` 加检测阶段（#150、#155）；E2E 启动前检查挂载配置可读（#162）。

## 2026-11-23（未发布）

- **兼容**：gateway 游标签名密钥改为 `HMAC-SHA256(SYSFIELD_MASTER_KEY, "sysfield-gateway-cursor-v1")`，跨重启稳定；**`SYSFIELD_MASTER_KEY` 缺失或短于 32 字节时 gateway 拒绝启动**。无法验签的导出游标返回 `410 {"error":"cursor_expired"}`（原为 400），消费者应丢弃断点重读。起因：生产重建 gateway 使检测服务 26 个断点全部失效（#119）。检测服务对 410 自动清断点并从头重读，`/v1/sources` 新增 `cursor_resets`、`last_cursor_reset`。
- **兼容**：评分服务只用一张比赛级服务凭据。新增可委托范围 `scoring:read`（必须绑定比赛）读 B 榜目标、快照与精简运行视图；**比赛级 `scoring:adjustment:write` 与 `analysis:observations:read` 不再能读 B 榜目标与快照**。评分器用 `BSCORE_PLATFORM_TOKEN_FILE`、`BSCORE_MODE=preview|publish`（缺省 `preview`，`--publish` 删除）；`DETECTION_ANALYSIS_TOKEN_FILE` 改名 `DETECTION_PLATFORM_TOKEN_FILE`，删除 `BSCORE_ADMIN_SESSION_FILE`、`BSCORE_PUBLISH_TOKEN_FILE`；compose 按服务拆分密钥，`bscore` 改名常驻的 `scorer`。旧接线已删除，现有部署需按新变量重配（#117）。
- **兼容**：检测与评分的部署面统一改名 detector：`deploy/detection`→`deploy/detector`，`DETECTION_*`→`DETECTOR_*`，`BSCORE_DETECTION_URL/TOKEN(_FILE)`→`BSCORE_DETECTOR_*`，密钥文件 `detection-*`→`detector-*`。使用旧变量名的私有配置必须改名；API 权限名、`services/detection` 路径不变（#128）。
- **行为**：访问审计记录调用者与路由模板：API 在响应上加五个 `X-Sysfield-Audit-*` 头，宿主 nginx 写入 JSON 审计日志并对浏览器隐藏；容器内 nginx 访问日志不再含查询串。API 镜像与宿主 nginx 配置一起更新，`nginx -t` 后 reload（#122）。
- **迁移 041**：`POST /v1/assignments/{id}/reset` 可带 `placement: {mode: require|avoid, worker}`（仅管理员），随请求存入 `reset_requests` 并在提交新一代的同一事务复制到 `assignment_generations`；带 `placement` 的重置不计自助次数和冷却；不带则行为不变（#141）。
- **迁移 042**：worker 登记可放入数据库表 `workers`（`pending/active/cordoned/retired`，令牌用 `SYSFIELD_MASTER_KEY` 派生的 AES-256-GCM 加密存库，禁止删除与改名），`api`/`gateway` 每 5 秒按 epoch 重载，cordon 与容量即时生效；一次性命令 `sysfield-match worker-registry import|list|cordon|uncordon|capacity`。不导入则行为不变（#142）。
- **部署**：数据库登记下 `./sysfield worker add --from <join> --admin <管理员> [--scenarios <目录>]`：探测 → `pending` → 回填赛题 revision（双重核对摘要，对不上整批停止）→ `active`，不重建服务；无迁移（#143）。
- **迁移 043**：管理员可确认不可达 worker 上的残留 `POST /v1/assignments/{id}/generations/{generation}/residue`（必须带原因；worker 仍应答则 409 `residue_worker_answering`）。确认只让重置不再等待该代自己的未完成操作、未注销 peer 与缺失的暂停证明，不等于释放；`residue.resolved_at` 仅在 worker 自己的释放证据出现时设置（#144）。
- **部署**：`./sysfield worker retire NAME --admin … --reason … [--carry-residue]`（仅数据库登记；只能从 `cordoned` 退役，要求无未释放拓扑与未注销接入租约；`retired` 永久保留、同名不可再登记）；`./sysfield worker up --env-file worker.env [--no-pull]` 一步启动 worker 主机；`./sysfield worker init|add|list|cordon|uncordon|capacity|adopt` 取代手抄四个变量（#145、#146、#133）。
- **部署**：`./sysfield detector up|publish|down|status`，每场比赛一套检测与评分（`publish` 须再输入比赛 ID）；`sysfield-match issue-service-credential`（`detector`/`scorer` profile，令牌只写文件）；`sysfield-match service-credential-status`（只读）；`./sysfield doctor` 只读体检（凭据到期读平台自己的值，7 天内告警，失败退出码 2）。无迁移（#134、#130、#138、#136、#137）。
- **兼容**：`.env.example` 与 compose 缺省值相同的 42 个变量改为注释行；部署文档补“数据放在哪里”。管理端签发服务凭据时身份只接受 `[A-Za-z0-9_-]`（#126、#125）。OpenAPI 导出 400 描述加引号，恢复契约测试（#129）。
- **文档**：动态 worker 与重置指定 worker 设计定稿；纠正管理员重置不检查配额与冷却；新增分布式部署快速开始；三机指南增加检测与评分一节；整理进行中文档（#140、#135、#139、#124、#131、#132、#123）。
- **测试**：弹性扩容全流程 E2E `make e2e-multihost-elastic`（#147）；L3-logistics-recovery 修复（#121）；比赛概览 UI 改进（#120）。

## 2026-11-22（未发布）

- **兼容**：检测服务遥测窗口只保存可合并的聚合状态，不再存原始事件（1120 联测 30 分钟库达 4.7 GB）；状态库表结构与规则摘要变化，**需用新数据目录重放归档，不能原地升级**（#113）。赛题启动时写 flag 的命令不再算敏感访问（策略新增 `expected_flag_provision_patterns`，同样需重放）（#114）。
- **行为**：检测服务查询读已提交快照，不再等待入库写事务（#112）；归档里尚无捕获的代次标 `pending` 而非错误（#111）；业务规则只保留赛题级归因，去掉按 Flag 归因分支，规则版本变化需新数据目录重放（#108）；原生日志解析移出核心层，命令行改为 `python -m detection.adapter.collector.logs`（#110）。
- **兼容**：下线旧的每蓝队账本链路：删除 `scripts/blue_team` 账本与发布链路、`deploy/blue-team`、`e2e-blue-team-scoring`，B 榜扣分只保留 `services/detection` 加评分桥；不保持兼容（#109）。
- **测试/文档**：E2E 修复赛题分层遗留路径、开赛前登录断言、dsh 属主、observability 夹具，补 `make e2e-release-lifecycle`（#106、#107）；CI 指南 `tests/ci/`（#105）。

## 2026-11-21（未发布）

- **行为**：独立告警服务（检测服务）、v2 评分桥与真实 dsh 端到端验收（#104）；选手赛题前置关系路线图（#103）；队伍全选与分页改进（#102）。
- **行为**：管理员响应显式返回队伍 `activated`，修复未激活队伍无法选择和导出邀请；非管理员仍不见该字段（#100，见[事故记录](incidents/2026-11-21-team-activation-selection.md)）。
- **行为**：新增正式赛题 `prod/L2-wp-portal`；`-backup` 重命名保留场景（`prod/L5-port-customs-backup`、`test/L3-logistics-recovery-backup`）；基础 Compose 的 Apply 默认超时由 `5m` 改为 `25m`（Ready 仍为 `30m`），显式配置优先（#98）。

## 2026-11-20

- **行为**：赛题目录按 `prod/`、`test/`、`archive/` 分层，目录名即身份（`L<难度>-<主题>[-vm|-mixed|-vN]`），同名跨层报错；`scenario templates` 与 `scenario import --all` 只覆盖 `prod/`；`scripts/scenario-requirements.json` 的键改为带 tier 的相对路径（#93，规则见 `campaigns/README.md`）。新增测试赛题 L3-logistics-recovery（#76）。
- **测试**：修复分层改名误伤 `ip ... dev` 命令及目录重构丢失的常量（#94，已进 `main`）；蓝队扣分的赛题级契约文档（#97，未发布）。

## 2026-11-19

- **兼容**：worker 在创建 Run 前以 `capacity admission rejected:` 拒绝 apply 是可重试错误，apply 保持 `pending`，诊断为 `waiting_for_worker`，同 key 同 payload 退避重试；其余 409 仍按 payload 冲突。新增 `make e2e-worker-admission`（#77，见 `incidents/`）。
- **行为**：归档时对 `pending` 且无 `external_ref` 的 apply，向 worker 受信任目录求证拓扑不存在后结清为 `apply_not_admitted`，不再提交 Destroy（#80）。
- **行为**：重置状态机：旧代清理未完成（`suspend_pending`）时重置返回 `reset_suspending`（#85）；`GET /v1/assignments/{id}/runtime` 增加 `reset`（#86）；管理员可放弃等待重置 `POST /v1/reset-requests/{id}/abandon`，旧代进入隔离、不复用 subnet/flag，`activate` 的重置阻塞收窄到目标 Assignment（#87、#88）。
- **兼容**：通用 B 榜快照改为 `GET /v1/b-score/snapshot?campaign_id=…`（删除比赛嵌套路径；缺少 `campaign_id` 返回 400）；删除 `POST /auth/oauth/join` 与队伍/赛题三元组环境反查（统一到 `POST /v1/campaigns/{campaign_id}/join` 与 Assignment ID），不留别名；`make build` 默认走统一 Compose 构建，`make build-binary` 输出到 `bin/`，移除 `build-api`（#89）。观测健康响应增加 `enabled`，区分未启用、查询失败与源未就绪（#91）。
- **行为**：多蓝队赛中告警扣分与 B 榜同步，新增只读 `GET /v1/campaigns/{campaign_id}/b-score/targets`，蓝席隔离凭据（#74，旧链路已于 11-22 下线）；真实闭环回归（#82、#83）。
- **文档**：编码代理文档体系（`AGENTS.md` 与 `docs/agents/`）、测试目录按环境分组、文档收束与三机部署指南（#79、#78、#84、#90）。

## 2026-11-18

- **迁移 039**：失败类别成为运行时契约：Sysbox 的 Run 失败返回 `error_class`（`retryable`/`terminal`/`unknown`/`needs_operator`）与有界 `error_code`；控制面持久化并按类别决策，`needs_operator` 直接升级为 `needs_recovery`（#70）。
- **行为**：core 与 app 称执行宿主为 worker（`Worker`、`RuntimeRevision`）；数据库列名、协议串 `agent.v1` 不变（#65）。选手页面说明环境失败原因，环境详情按代显示运行位置与诊断（#58、#59）。
- **测试**：真实栈重现三起现场事故（`make e2e-failure-recovery`，要求 Sysbox 镜像不早于 `81d878f8`）；多宿主套件跑完整场比赛及失败场景（#55、#61、#62）。
- **兼容**：Sysbox 侧变化（sysfield 行为不变，只有单元与 CI 验证）：边界收敛，一个 API 一个 agent，跨宿主分片退役，SysArmor 采集器归赛题场景所有，时间预算与卡住处置合同（#116–#121）；Destroy 处置未结 Reset/Adopt（#122–#123）；宿主残留清理更完整（#109–#113）；命令行 `gc` 与 Destroy 共用 `OwnedInventory`（#108）。能力边界与升级步骤（037、038）见文档（#69、#57、#67、#66）。验收基线更新到 Sysbox `62295506`（#68）。
- **文档**：赛题 Windows AD 迁移到自装采集器（#71、#73）；卡住处置合同（#72）。

## 2026-11-17

- **迁移 037**：每台执行宿主一套独立 Sysbox，调度在 sysfield：`SYSFIELD_SYSBOX_WORKERS_JSON` 清单为每个拓扑选 worker，记录在 `runtime_placements`，之后该拓扑的调用都发往这台 worker；不再接受跨宿主分片的赛题；未配清单沿用单机配置；`GET /v1/assignments/{id}/runtime` 返回拓扑、worker 与诊断（#49）。
- **迁移 038**：失败的清理会被重试（30 秒起加倍、最长 10 分钟）；被 worker 以内容冲突拒绝的 apply 按失败处理；运行视图新增诊断 `retrying_cleanup` 与 `retries`，`needs_recovery` 改为“同一清理失败 5 次以上”（#52）。
- **行为**：B 榜 objective 级扣减：指令可设置环境默认比例或单个 objective 覆盖，显式 0% 与恢复默认值区分（#48）。多 worker E2E 基础架构（#45、#47 及 worker-e2e 系列）。

## 2026-11-16

- **行为**：分析服务与 A/B 双榜（#40、#41、#46）：比赛级分析只读范围、保留环境分页目录、服务凭据管理页面与两级管理后端；最终扣减指令的幂等与版本处理、局部后台 B 榜投影，A 奖励不变；双榜与环境 flag 明细展示。独立分析规则与真实数据面联调属后续 PR。
- **行为**：观测查询遇到没有事件的时段直接跳到下一条事件（#39）。

## 2026-11-15

- **迁移 033**：动态锁分计分：开赛选择并冻结策略，默认界面最低 90%、半衰 5 队，目标计数、奖励与审计原子提交；既有比赛保持固定分（#37）。
- **行为**：比赛内排名、真实队名与一致性快照（#36）；多选未激活队伍签发并导出邀请，不撤销已激活队伍凭据（#38）；Office 内网 v2 双 flag 赛题（#31）。
- **文档**：文档体系收敛为 12 份核心指南与单一分类入口，ROADMAP 与 ongoing 分工（#35）。

## 2026-11-13 及以前

- 11-13：集成 UI、队伍邀请导出和注册配置修复（#32）；默认关闭普通用户自助注册，既有登录与队伍激活不受影响。前后端需匹配版本，源码合入不代表已部署。
- 11-10：统一浏览器身份并增加队伍激活邀请（#10）；迁移使旧会话与凭据失效，维护窗口、备份与恢复见[运维](../guides/run-a-competition.md)。有界并发提交与持久审计（#11）。
- 11-09：拆出公开站并简化比赛平台，公开站和 Benchmark 由独立仓库维护；集成赛题发布控制（#9，见[比赛模型](../concepts/competition-model.md)）。
- 11-05 至 11-08：接入签名 host-supervisor 协议，资源释放要求绑定清理证据，新增只读升级兼容预检；生命周期释放证据与精确暂停记录收敛（#6、#8）。不允许以独立 404、旧回执或缺失 journal 推断资源已释放。
- 11-04：技术名称与入口统一为 sysfield；已持久化的身份、加密域与已发布迁移保留兼容语义，配置转换不自动迁移真实数据库或卷，详见[部署与配置](../guides/deploy.md)。

## 追溯基线

- 历史摘要的整理前基线为 `bebf8969`，旧设计、计划、评审与验收材料可通过 `git show bebf8969:docs/archive/<历史路径>` 追溯；当时的测试数字与限制只适用于该基线。
- Sysbox 的版本基线：双 worker 套件要求镜像不早于 `81d878f8`（Sysbox #106），Apply 自检被取消误报的修复自 `c530cadc` 起（#107），验收基线为 `62295506`；这些随各自 Sysbox PR 更新，不在此处重复。
- 更早历史通过 Git 查询；不把旧方案或未执行计划登记为已交付能力。
