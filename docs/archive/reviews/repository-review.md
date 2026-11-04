# CyberField 仓库实施审查与跟踪

2026-10-07：新一轮五项 P1/P2 修复及分层整理已完成，详见 [修复验收](../acceptance/2026-10-07-review-remediation.md)。真实 E2E 16 项、浏览器 82 项及全新 PostgreSQL 全套验证通过。下文保留历史批次记录。

2026-10-02 更新：Loki 故障补发与 observations 引用写入已实现，新增 e2e-recovery；见 [补发与恢复验收](../acceptance/2026-10-02-replay-recovery-acceptance.md)。下文旧审查对观测缺口的描述保留为当时事实。

2026-09-30 补充：共享部署栈 4 项完整比赛 E2E 已通过，包含此前缺少的 Docker 管理网段真实报文断言；详见 [验收记录](../acceptance/2026-09-30-fullflow-acceptance.md)。下文历史批次记录保留其当时的验证范围。

- 复核日期：2026-09-28
- 缺陷审查基线：`8a973ff`；下列描述针对基线。首批修复已在 fix/access-control-and-e2e-cleanup 分支实施，见文末记录。
- 本版取代初版优先级：按现有功能影响和证据排序，不以引入 OTel、对象存储、SysArmor 集成或重写模块作为目标。
- 审查重点：WireGuard 接入、资源清理、离线发布、观测代码及测试边界；不是完整渗透测试或生产环境认证。
- 架构取舍、批次依赖与验收门槛：[架构 Review 与修复优先级](../design/architecture-review.md)。

## 结论与证据标准

当前没有证据支持整体架构重写。应先修复接入数据面与清理命令，再处理离线发行和观测实现的小范围缺陷。继续保留 core/app/adapter 分层、模块化单体、现有 PostgreSQL、Loki 和文件落盘。

证据分为：已复现（本地隔离测试或命令替身）、静态确定（完整调用链可定位）、需实机验证（受宿主机防火墙或实际运行状态影响）。优先级 P0 表示对外或多队部署前必须处理的安全边界，P1 表示核心可用性或发布问题，P2 表示局部正确性与维护问题。

## 本轮验证记录

| 检查 | 结果与边界 |
|---|---|
| `go test ./... -count=1` | 通过；PostgreSQL 集成用例不能因此视为通过 |
| `go vet ./...` | 通过 |
| `npm --prefix web run build` | 通过 |
| `npm --prefix web run test:browser -- --workers=4` | 68 通过；fixture/mock 测试，存在少量未 mock 请求连接真实 API 失败的日志 |
| `python3 -m pytest tests/python tests/e2e/unit -q` | 116 通过、1 失败；失败是离线镜像 manifest |
| PostgreSQL 测试单独核对 | 57 个用例中 51 个跳过、6 个通过；未设置测试数据库连接 |
| `make test-db PROJECT=cyberfield-review` | 被 Docker socket 权限阻断，未完成数据库集成验证 |
| 临时 Go overlay 探针 | 复现隧道地址碰撞及 wireguard-go 路由覆盖、控制 handler 无凭据变更、event_type 误判；探针成功意味着缺陷被复现 |
| `make e2e-clean` 命令替身测试 | Docker 完全替换为临时脚本；没有运行实际删除命令，确认普通比赛容器和网络会被纳入删除 |

临时探针使用 `/tmp` 文件和 Go overlay，未向仓库加入测试文件；没有改动真实网络、peer 或比赛资源。WireGuard 高风险结论另经独立只读复核。完整 WireGuard/Sysbox E2E 本轮未运行。

## 必须优先修复

### F01 · P0：WireGuard 控制 API 缺少服务鉴权和完整访问隔离

- 状态：VERIFIED（2026-09-29 实机）。证据：基线 handler 行为已复现；隔离栈上选手从隧道内到不了数据面控制口 `100.64.0.1:<控制口>`，同一轮运行控制面正常签发并打通 3 个赛题。
- [handlers.go](../../../services/match/cmd/sysfield-access/handlers.go) 直接暴露注册和删除 peer；[Compose](../../../deploy/compose.yaml) 使用 host network、默认监听 `:39881`。
- [main.go](../../../services/match/cmd/sysfield-access/main.go) 的 INPUT 规则阻止环境网段和 overlay 到管理网段，但没有显式阻止隧道客户端访问 overlay 网关 `100.64.0.1` 的控制口。
- 隔离 httptest：不带身份凭据的 POST 返回 202，并修改了 fake WireGuard device。宿主机 INPUT 默认允许且无其他防护时，隧道用户具备触达控制 API 的路径；本轮没有进行网络攻击测试。
- 最小处理：控制 API 增加服务鉴权；限制监听/网络可达范围并显式拒绝选手访问控制口。无需建立新的通用权限框架。
- 同批处理：生成服务器私钥时不应把明文私钥打印到日志（main.go 的 generated 分支）。
- 验收：无凭据注册/删除被拒；合法控制面请求成功；来自选手隧道和非授权宿主机入口的请求不能修改 peer。

### F02 · P0：缺少服务端按 peer 限制环境目的网段的规则

- 状态：VERIFIED（2026-09-29 实机）。证据：静态确定的 ACL 缺口已复现；隔离栈上放宽 A 队客户端路由（AllowedIPs + 配套 ip rule 同时改）去声明 B 队网段后，A 仍到不了 B 队环境，也到不了数据面控制口，而 B 能到达自己的环境。2026-09-30 共享部署复验已补管理网段 172.16.0.0/12 的真实报文用例并通过，见文首验收记录。
- [grant.go](../../../services/match/internal/app/access/grant.go) 注册 peer 时仅传入隧道源 `/32`，授权环境网段只放在客户端下载的配置里。
- [WireGuard main.go](../../../services/match/cmd/sysfield-access/main.go) 放行整个 overlay 源段的转发；其隔离规则没有把一个 peer 限制到自己的环境目的网段。
- 用户可改变客户端路由；因此客户端配置不能作为服务端队伍隔离的依据。其他环境是否最终可达还取决于宿主机路由和场景自身规则。
- 最小处理：给数据面传递被授权的环境网段，并在服务端按隧道源地址和目的网段放行，其他目标拒绝；撤销时同步删除规则。
- 验收：A 队可达自己的环境，修改客户端路由后仍不可达 B 队环境；同时验证旧 generation 和管理面不可绕过。

### F03 · P1：隧道地址哈希分配会碰撞并覆盖 peer 路由

- 状态：VERIFIED（2026-09-29；数据库证据）。证据：碰撞样例已复现；真实 PostgreSQL 上 32 并发分配无重复、撤销未确认不释放、池耗尽显式报错。地址唯一性的实机表现随 R1 的跨队验收一并确认（两队分到不同网段）。
- [profile.go](../../../services/match/internal/core/access/profile.go) 仅使用 SHA-256 首字节取模 253，且没有唯一性检查。
- 使用生产 `DeriveAssignmentID` 为 campaign=review、revision=rev-review、team-000 起生成合法 assignment；第 14 个样本中，team-009 与 team-013 同为 `100.64.0.15`。
- 使用项目实际 wireguard-go 依赖的 AllowedIPs 表插入相同 `/32`，后注册 peer 覆盖前一个 peer 的路由归属。无需等待地址池耗尽才发生。
- 最小处理：推荐持久化唯一地址分配；最低要求是同设备有效地址唯一、冲突拒绝覆盖。明确同一 assignment 是否允许多个活跃 peer。仅增加 hash 位数不能消除地址池碰撞。
- 验收：并发分配不重复，重新 provision 行为明确，撤销后释放规则正确，地址耗尽返回明确错误。

### F04 · P1：WireGuard 重启丢失 peer，接入包缓存不会自动修复

- 状态：VERIFIED（2026-09-29 实机）。证据：隔离栈上只重启 cyberfield-wg，同一份 wg0.conf 恢复读到同一个 flag（环境未重建）、全程未重新 provision；撤销该租约后再重启并等过恢复周期，同一配置读不到 flag。过期/归档/旧 generation 分支为真实 PostgreSQL 证据。
- [WireGuard main.go](../../../services/match/cmd/sysfield-access/main.go) 启动时重建设备和内存 peerStore；没有持久恢复路径。
- [provision/service.go](../../../services/match/internal/app/provision/service.go) 的 Ensure 对有效缓存直接返回；[validatePackage](../../../services/match/internal/adapter/httpapi/package.go) 只检查 assignment 与比赛窗口，没有验证 peer 是否存在。
- [控制面后台循环](../../../services/match/cmd/sysfield-match/main.go) 原先仅处理过期和撤销，没有恢复有效租约的 peer。即使固定服务器私钥，这一缺口仍存在。
- 已实施：控制面按轮重放仍有效的持久化租约，按原公钥/地址/授权网段/到期注册；查询层拒绝已撤销、已过期、已归档、旧 generation 和窗口外租约，注册前后各校验一次以覆盖恢复中被撤销和响应丢失；数据面把未变更的重放视为空操作，避免每轮重放造成周期性丢包或授权空窗。接入包与数据面状态因此保持一致，反复下载失效缓存不再被当作恢复方式。
- 已实施：回撤路径只在数据面确认删除后才释放地址（否则地址会被让给下一队、被数据面以冲突拒绝，且已标记 deregistered 的行不再进入待注销扫描）；`CYBERFIELD_WG_PRIVATE_KEY` 留空改为启动错误，否则默认部署会静默使用临时身份，本项修复完全失效。
- 验收：只重启 WireGuard 服务，已有有效接入能够恢复；已撤销和已过期 peer 不复活。单元与数据库用例已覆盖，实机验收未执行。

### F05 · P1：e2e-clean 会把普通比赛资源纳入删除

- 状态：VERIFIED（2026-09-30 真实 daemon）。证据：基线已通过命令替身复现；新增可选用例在真实 Docker 上自建一个生成的 E2E 项目与两个 decoy（`sysbox-lab-cf-decoy` 容器、`sysbox-nat-lab-cf-decoy` 网络，即旧实现按前缀删除的形态），跑真实 `make e2e-clean` 后项目资源全清、decoy 原样存活且仍在运行、其他 compose 项目零损失、重复清理为幂等空操作。**该用例只作用于自己创建的资源**，默认 skip（`CYBERFIELD_E2E_CLEANUP_REAL=1` 才跑）。同批修掉一个只有真实 daemon 才暴露的缺陷：`docker stop --timeout 20` 在本机 Docker CLI 上是未知选项（exit 125），导致「先正常停止再删除」这一步从未真正执行——替身测试只断言参数列表，看不出来。
- [Makefile](../../../Makefile) 的 e2e-clean 前半段限定了测试 Compose 项目，后两行却全局筛选 `sysbox-lab-cf-` 容器和 `sysbox-nat-lab-cf-` 网络。普通比赛使用相同 cf- 命名空间。
- 在没有任何 E2E Compose 项目的模拟中，只要普通比赛资源匹配该前缀，仍会执行对应 rm 命令。
- 最小处理：按测试运行记录、标签或明确的测试 campaign/topology 清理，移除全局前缀兜底。
- 验收：普通比赛和 E2E 资源同时存在时，只清理本次测试资源；无法确认归属时不删除。

### F06 · P1（离线发行阻塞）：镜像清单缺失 16 个引用 —— 已作废

- 状态：**WITHDRAWN（2026-09-29）**。原证据：Python 用例 `test_official_scenario_manifest_covers_every_oci_source` 可复现 missing=16、unused=0。
- 作废理由：决定不再沿用现有离线实现，离线能力另行设计。随该实现一并删除的是 `scripts/offline_bundle.py`、`deploy/offline/`（含清单与 tools）、离线用例、Makefile 的 `offline-pack`/`offline-up` 与文档；因此"离线发行"这条验收项本身撤销，而不是把它算作已修。
- 作废**不覆盖**的遗留问题，单独立项：`campaigns/scenarios/test-L3-tree-alpha` 与 `test-L3-five-tier` 的 `sysbox_image` 资源引用 11 个 `cvelab-runtime-<CVE>-<hash>:latest`，并各钉了 sha256 摘要。全仓库没有任何构建脚本或 Dockerfile 产出这些 tag，本机 docker 中为 0，也不属于任何 registry 命名空间；HCL 用的是 `kind = "oci"` + `substrate.docker.local`，即要求本机镜像已存在。**这两个 L3 场景当前在任何环境都建不起来**，与离线打包无关。需要确认其构建/导入来源，或决定这两个场景是否继续留在官方场景集。

### F06b · P1：L3 场景引用的 cvelab-runtime 镜像无来源

- 状态：OPEN。证据：`grep -rl cvelab-runtime` 仅命中那两个 HCL；`docker images | grep -c cvelab-runtime` = 0；仓库内唯一的镜像装载代码已随 F06 一并删除。
- 影响：`test-L3-five-tier`（6 个 target）与 `test-L3-tree-alpha`（5 个 target）无法创建环境；平台侧表现为拓扑收敛失败（apply 时 `docker pull <source>` 失败，错误里带镜像名），而不是启动期报错。
- 性质：这两个场景是**外部贡献**的，镜像由贡献者在别处构建。根因不是"漏填清单"，而是场景契约只描述拓扑、不描述制品供给——分析见 [场景制品](../design/scenario-artifacts.md)。
- 处置分两半：
  1. **来源**（贡献者）：构建配方 / 镜像制品 / 可拉取的 registry 引用，三选一；确定前这两个场景应视为**不可交付**，不要留在"看起来能用"的状态。
  2. **早发现**（sysbox）：`sysbox_image` 的 OCI 分支在 preflight 里被跳过，缺镜像只有 apply 才暴露；请求见 [缺口同步 §7](../design/sysbox-gaps-and-sync.md)。cyberfield 侧不新增清单、不新增契约，只可选地把 preflight 结果映射进已有失败字段。
- 验收：在目标主机上把这两个场景的拓扑拉起来（或明确标记不可交付）；sysbox 侧修好后，对 L3 拓扑跑 `GET /v1/topologies/{t}/preflight` 能直接指出缺失的镜像名。

## 局部修复与精简，不需要架构改造

| 编号 | 问题与证据 | 最小处理 |
|---|---|---|
| F07 · P2 | [eventType](../../../services/match/cmd/sysfield-observation-consumer/main.go) 从 JSON map 取第一个非 time 键；同一含 node_name 的事件重复处理 1000 次得到两种类型。**已实施**：显式列出 Tetragon 信封字段（time/node_name/cluster_name），事件类型是剩下的唯一键；出现两个候选时报 "unknown" 而不是随机挑一个——新信封字段会显式暴露，不会静默错标。回归覆盖 1000 次一致性与 6 个边界 | 明确识别事件字段并补测试，不需要 OTel |
| F08 · P2 | [campaignDir](../../../services/match/cmd/sysfield-observation-consumer/main.go) 依赖 `-team-` 分隔符，而 `DeriveTopologyName` 产出 `cf-<campaign>-<team>-<short>-g<N>`——**该分隔符根本不存在**，只在 team id 恰好以 `team-` 开头时命中；磁盘上已留下 `<base>/cf-test-kickoff-1-2401112011-…-g0/observations/<同名>/` 这类错误归档。**已实施**：删除该推导，原始记录按完整 topology 落盘（`<base>/observations/<topology>/`），Loki 标签去掉无法得知的 `campaign`（宁缺勿错）。campaign 归属留给能读数据库的消费者，与包注释声明的「竞赛盲」一致。无活引用被破坏：`observations` 表没有写入方（已知缺口），`external_ref` 尚无生产者，文档已改指 topology 路径 | 原始记录按完整 topology 定位；不要继续扩大字符串解析规则 |
| F09 · P2 | [ReconcileExpired / ReconcileRevocations](../../../services/match/internal/app/access/revoke.go) 首项错误会结束本轮剩余处理；外层周期会重试，因此不是所有失败都永久卡死。**已实施并补真实规模验收**（R1 逐项继续并聚合错误；每项 2s 限时；两个清理循环各自独立轮预算）。真实库上补做的规模用例又暴露一个同类缺陷并已修：两个清理循环此前每轮都从同一队首开始，少数「永远吃掉自己那一份预算」的项会让**待注销集合永不排空**——实测两轮受限预算下 40 个待注销项零释放。现改为轮转游标 + 到点即停（到点即停是游标有意义的前提：在已过期 ctx 上继续遍历会把游标推到列表末尾，正好抵消轮转），修后同样两轮释放其余 38 项 | 逐项继续、聚合错误；同批检查超时预算，无需新建队列服务 |
| F10 · P2 | [Vite proxy](../../../apps/match/vite.config.ts) 全部 /v1 发往 cyberfieldd，而生产 [Nginx](../../../deploy/nginx.conf) 将 observations/stream 发往 gateway——开发侧该路径要么 404，要么绕过网关鉴权。**已实施**：Vite 增加同一条 stream 规则指向网关（本机 39882）并排在 `/v1` 前缀之前；新增 `tests/python/test_web_proxy_routes.py` 把两份配置当数据比对（谁服务 stream、谁服务其余 API、规则顺序、匹配方式），三种分叉注入均使对应断言失败 | 对齐开发与生产路由，补 smoke test |
| F11 · P3 | [scoring Submit](../../../services/match/internal/adapter/postgres/scoring_store.go) 的 prior 查询结果未使用。**已实施**：删除该 count 查询（它算的是动态计分所需的 prior solves，而规则从未接入）；事务、唯一约束与计分行为不变，真实 PostgreSQL 用例通过 | 删除无效查询；保留事务和唯一约束，不改变计分规则 |
| F12 · P3 | internal/core/scoring 的 `Event`/`Award`/`Rule`/`LockedDynamic`/`Fixed`/`ErrInvalidEvent` **全部零包外引用**，只被自身单测覆盖；生产提交在 store 里内联套用固定分。**核对结论：不删，保状态标注**——它是已执行计划 `docs/archive/plans/2026-09-14-internal-scoring-migration.md` Task 1 的交付项（"初期实现固定分和解题时锁定的衰减分"），删掉会抹掉该计分语义的唯一书面表达。已在包注释写明「规则词汇，不是活路径」与实践落差；若要删，重新立项即可（git 可回滚） | 核对后决定是否删；不为使用抽象而重写当前计分链 |
| F13 · P2 | make test-module 仅执行 tests/python，遗漏本轮已运行的 67 个 tests/e2e/unit 用例。**已实施**（R0-B 批次）：默认模块测试纳入 `tests/e2e/unit`，CI 改用有效的 `e2e-allinone` 入口并显式指定 Python | 纳入默认模块测试入口 |

观测文件没有轮转、Loki 推送失败缺少补发属于现有运维限制。若当前运行时间或磁盘占用已经受影响，优先加容量监测及最小轮转；不能仅凭未来多机设想就把 OTel、通用归档系统设为发布前置条件。

## 暂时不动，以及对初版审查的修正

- 不按主观完成度百分比排期；初版 60%–90% 等数字没有测量依据，撤回。
- observations 的空写入链路是已知功能缺口。保留并标明范围，等明确的历史观测需求再补；不因表为空就删表，也不强迫当前建设通用 source/segment 平台。
- provision 注入 Clock 是可测试性改进；没有复现时间相关错误，不列为紧急修复。
- 单进程协调锁已有明确单控制平面部署约束；在未计划多个 API 副本时，不引入分布式锁。多采集主机与多控制面副本不是同一问题。
- 不拆微服务，不重写 core/app/adapter，不换 PostgreSQL/Loki，不为形式统一重构已经工作的前端。
- OTel、对象存储、VM/Firecracker、SysArmor Manager 集成是能力建设项，不能替代上述现有缺陷修复。部署图中的虚线只表示讨论中的可选路径，不是已承诺的实施任务。
- 根目录 AGENTS.md 是被 .gitignore 忽略的本地参考文件；其内容确实与项目不符，但不应作为仓库生产代码缺陷计入优先级。
- docs/archive/legacy/advise.md 是用户已有未跟踪文件，不能仅因未跟踪就列为必须删除或整理的问题。本轮未改动它。
- 初版引用“一项失败不阻塞其他候选”的文档语句属于 campaign expiry，不能直接作为 lease 循环的契约证据；F09 改用实际代码行为说明影响。

## 建议实施顺序

1. R0-A / R0-B：F01 控制口安全、F05 清理误删保护，独立补丁并行推进。
2. R1：F03 唯一地址分配与 F02 服务端目的 ACL，同批实施；地址唯一性先于 ACL 最终验收。
3. R2：F04 重启恢复建议在 R1 后合入，但可独立实现并处理冲突及并发撤销；F09 可独立修复。
4. R-Publish：F13 测试入口已实施；F06 随旧离线实现作废（2026-09-29），其遗留的 L3 场景镜像来源问题改记 F06b，独立于发布路径。
5. R3 / R4：F07–F08、F10–F12 的小范围修复与精简；F12 保持候选，不混入额外平台建设。

## 跟踪方式

每项以 OPEN → IN_PROGRESS → VERIFIED 跟踪；记录修复提交和验收命令。静态缺口补丁完成后，涉及真实网络和恢复行为的事项必须补实机证据才能标为 VERIFIED。F01–F04 已在 2026-09-29 的隔离栈验收中转为 VERIFIED（各自的证据来源与未覆盖面写在条目内）；F13 已实施且为单元证据；F05 只有替身证据（真实破坏性清理未执行）；F06 已作废（其遗留的 L3 镜像来源问题另记 F06b，状态 OPEN）；F07/F08/F10/F11 已实施并补回归，F12 已核对并决定保留 + 标注状态（不删）。验收命令：`sudo env "PATH=$PATH" make e2e-allinone PYTHON=python3`（4 passed in 284s），边界见 [架构 Review 第 9 节](../design/architecture-review.md#9-实机验收记录)。

## 严格复核与首批修复补充（2026-09-28）

- F01–F06 核心结论保留。P0 是项目上线门槛；不能由 httptest 推断现场、公网或跨队攻击已成功。F03 的数据库分配及 R1/R2 顺序是推荐方案，非唯一可行路径。
- F08 影响 campaign 目录和标签正确性；完整 topology 仍参与分流，未证明因此发生跨队读权限绕过。F10 当前没有前端页面调用 stream，属于开发接口一致性，不是已复现的浏览器用户故障。
- F09 撤销标记成功后的失败会由 pending 扫描重试，应描述为本轮拖延而非必然永久卡死。新恢复机制必须与撤销协调，避免已清理 peer 被重新注册；当时尚未实现自动恢复，不能把这一竞态描述为现有事故。该要求已在 R2 实现时落实（见下文 R2 进展）。
- 本仓库 .gitea/workflows/test.yaml 配置了 PostgreSQL 集成测试；本地跳过不能说明 CI 未运行。复核额外发现该工作流调用已删除的 make e2e-platform，已与 F13 测试入口一起修正。
- 首批 F01：增加专用 Bearer 服务凭据和隧道到宿主 INPUT 拒绝规则，移除私钥日志；客户端禁止转发凭据到重定向目标。需要在维护窗口同步更新两个服务并配置 CYBERFIELD_WG_CONTROL_TOKEN。
- 首批 F05：按严格 E2E Compose 项目名和 project 标签清理，全部清单成功后先 stop 再 rm；无标签的 Sysbox 残留不自动删除，避免误删普通比赛。
- 未修改真实比赛网络、peer 或数据；临时 HTTP 测试经授权在本机执行。F06 当时是已知失败，没有用忽略测试掩盖；该实现已于 2026-09-29 整体作废并删除，Python 模块测试随之恢复全绿。

首批提交：cd139b3（R0-A）、56e1452（R0-B/F13）。最终 Go 回归、WireGuard race、vet、两份 Compose 校验通过；Python 123 通过、1 个原有 F06 失败。真实数据面和数据库验收仍未完成，未部署或推送远端。

## R1 进展（2026-09-29，Asia/Shanghai）

F02/F03 已实施：持久化唯一地址、服务端双向目的地址/到期策略、v2 控制协议与删除确认、旧租约升级保护。已增加并发分配、池耗尽、双向拒绝、迟到注册、失败补偿和协议混部署回归。F09 的快速错误短路已修，整轮超时公平性留待后续验收；F04 的自动重启恢复尚未实施。旧审查中“数据库测试因权限阻断”的记录保留为当时事实，本批已获授权使用隔离临时 PostgreSQL 完成集成验证。升级步骤见 operations.md。

R1 最终验证：Go 全量测试、WireGuard/access/adapter race、go vet 通过；make test-db PROJECT=cyberfield-r1 在独立一次性 PostgreSQL 上通过，覆盖并发分配、池耗尽与升级拒绝。旧迁移文件未修改。没有部署或修改真实比赛网络，F04 仍待实现。

## R2 进展（2026-09-29，Asia/Shanghai）

F04 已实施：控制面按轮重放仍有效的持久化租约，按原公钥、原隧道地址、原授权网段和原到期时间重新注册，不生成密钥、不分配地址、不重建接入包，因此选手用手里的接入包重连即可，接入状态与数据面保持一致。资格判断落在查询层和调用方两处，已撤销、已过期、已确认注销、assignment 非 active/ready、generation 变更、比赛非 open 或窗口外的租约都不会恢复。注册前后各读一次租约，覆盖「读到有效状态后立即撤销」与「注册成功但响应丢失」两种交错：前者回撤刚注册的 peer，后者保留租约等待幂等重放。数据面把未变更的重放视为空操作，否则每轮重放都会给在线队伍造成周期性丢包和授权空窗。

F09 在 R2 补齐恢复路径同样逐项继续；撤销与过期清理的每一项各自限时 2s，两个清理循环各自获得独立的 10s 轮预算，数据面停止响应时第一项不再吃掉整轮，被截断的项由 pending 扫描重试。

恢复新增独立周期 CYBERFIELD_ACCESS_RECOVERY_INTERVAL（默认 30s）与固定数据面私钥前提，见运行指南。

R2 最终验证：go test ./... -count=1、cmd/cyberfield-wg、app/access、adapter/wireguard、adapter/postgres 的 race、go vet 通过；make test-db PROJECT=cyberfield-r2 在独立一次性 PostgreSQL 上通过，新增用例覆盖全部失效条件与租约字段一致性。既有用例的租约清理已补齐，套件不再依赖执行顺序。真实 WireGuard 隧道上的「仅重启数据面即恢复」尚未验收，F04 记为 IMPLEMENTED。本批没有部署或推送。

R2 独立复核：锁序、数据面空操作条件、恢复查询的资格判断、生产组装与轮次上界均未发现问题。修正了复核指出的回撤路径未确认删除即释放地址（会把手里的地址让给下一队并被数据面拒绝，且不再重试）、数据面身份留空时静默使用临时身份使恢复能力在默认部署下失效、恢复周期缺少下限、被跳过的轮次静默无日志、恢复 worker 组装无测试覆盖、以及一处修复前后都成立的空断言。`CYBERFIELD_WG_PRIVATE_KEY` 留空现在是启动错误（compose 亦为必填），一次性自测用 `CYBERFIELD_WG_ALLOW_EPHEMERAL_IDENTITY=true` 显式选择。复核确认的两处有意选择（单项预算含等锁时间、恢复不重复 Observe）已写入注释。

R2 E2E 载体：复核指出 `tests/e2e/` 没有重启/恢复用例，验收项缺自动化载体。已在 e2e-allinone 补一条只重启数据面的用例（同一份 wg0.conf 恢复、flag 不变、不再 provision），并带撤销后的负向对照；配套 `Stack.restart_data_plane()`、`ReferenceContestant.connect()/read_flag()`、E2E 侧 2s 恢复周期，以及 5 个 harness 单元用例。首次实机运行中该用例的三条实质断言全部通过（恢复、环境未重建、撤销不复活），整条因用例自身缺 `wait_ready()` 在收尾失败，已修待复跑；R2 因此仍是 IMPLEMENTED。

R1 覆盖缺口（同次运行发现并已补）：E2E 此前没有跨队可达性断言，F02 的「改客户端路由后仍无法访问 B 队与管理面」在实机上没有被覆盖。新增 `test_widened_tunnel_reaches_only_its_own_environment`：先证明 B 能到自己环境，再把 A 的配置同时放宽 AllowedIPs 与配套 ip rule 行去声明 B 的网段和数据面自身地址，断言 A 仍只到得了自己的环境、到不了 B、也到不了数据面控制口。尚未执行。

跨队 API 权限同样此前无断言：浏览器队伍的守卫只验身份不验 assignment 归属，归属靠 package/activate handler 与 scoring store 各自检查。新增 `test_contestant_cannot_act_on_another_teams_assignment`（A 的 session 打 B 的 assignment 必须 403 且不产生计分，打自己的不得被 403），不激活 assignment 所以不产生环境。agent token 分支仍缺专门跨队断言。
