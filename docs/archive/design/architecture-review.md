# CyberField 架构 Review 与修复优先级

验收更新（2026-09-30）：共享部署栈 4 项比赛 E2E 实机通过，含管理网段探测；参见 [完整流程验收](../acceptance/2026-09-30-fullflow-acceptance.md)。下文旧批次中的“待执行”仅描述其记录时点。

- 日期：2026-09-28
- 审查基线：`8a973ff`
- 文档状态：已完成严格复核；R0-A/R0-B 已在修复分支实施，真实网络验收待完成。
- 适用范围：当前单控制平面部署及现有比赛、接入、清理、发布链路。
- 详细证据与问题编号：[仓库实施审查与跟踪](../reviews/repository-review.md)。本文件维护架构取舍、依赖与交付顺序，问题复现证据仍以该清单为准。

## 1. 总体结论

保留模块化单体、core/app/adapter 分层、现有 PostgreSQL、Sysbox、WireGuard、Loki 和本地事件文件。没有证据支持整体重写、拆微服务或更换数据库。

当前迫切问题集中在三处：

1. 接入数据面：控制 API 的信任边界、peer 的目的网络限制、隧道地址唯一性和重启恢复未形成完整闭环。
2. 运维清理：E2E 清理命令使用了普通比赛也会命中的资源前缀，删除范围失控。
3. 离线发布：镜像清单与正式场景引用不一致，现有打包检查失败。

优先修复现有功能的正确性与隔离。OTel、对象存储、完整观测归档、SysArmor 集成和 VM/Firecracker 能力单独排期，不作为这些修复的前置条件。

## 2. 保留的架构与必要的局部调整

| 边界 | 保留 | 需要调整 |
|---|---|---|
| CyberField 控制面 | 比赛、身份、授权、租约和接入包编排 | 将有效接入状态持久化到足以恢复的程度，避免把缓存包有效误认为数据面有效 |
| WireGuard 数据面 | 独立进程、只理解 peer/地址/网段 | 服务请求鉴权、服务端目的网段 ACL、幂等应用和撤销 |
| 持久化 | 现有 PostgreSQL 与追加迁移 | 唯一地址分配与必要的恢复字段；不引入另一套数据库或分布式锁 |
| 资源生命周期 | 现有 reset/archive/reconcile | 对账有效接入；撤销失败继续重试且不提前复用仍被占用的地址 |
| 测试与运维 | 现有 Make/Python/Go 测试入口 | 限定测试资源清理范围，纳入遗漏用例，补真实网络验收 |
| 观测 | 当前 Tetragon/obs/文件/Loki | 修正已复现的字段解析和代理路由问题；不为此重建观测平台 |

单机控制面的进程内锁继续保留。多宿主机采集不等于多个 API 副本，不把高可用改造捆绑进本轮。

## 3. 风险等级与修复顺序

风险等级不等于代码合入顺序。F01/F02 的 P0 是本项目多队上线验收门槛，不表示所有实际部署已经证实可被利用。本轮建议采用同一隧道内按源地址限制目的网段的 ACL，因此最终验收要求有效地址唯一；持久化数据库分配是推荐实现，非唯一可行方案。冲突时拒绝覆盖可先作为止损。

| 批次 | 问题 | 风险 | 建议交付 | 依赖 | 状态 |
|---|---|---|---|---|---|
| R0-A | F01：控制口无鉴权、隔离不完整；私钥日志 | P0 | 独立安全补丁 | 无 | VERIFIED（2026-09-29 实机） |
| R0-B | F05：E2E 清理误删范围 | P1，破坏性操作 | 独立清理补丁，可与 R0-A 并行 | 无 | VERIFIED（2026-09-30 真实 daemon，仅作用于用例自建资源） |
| R1 | F03：地址碰撞；F02：服务端缺少目的 ACL | P1 + P0 | 同一批次，先唯一分配再实现并验证 ACL | 协议需协同更新，可独立开发 | VERIFIED（2026-09-29 实机；管理网段规则仍为单元证据） |
| R2 | F04：重启无法恢复；F09：撤销/过期首错即停 | P1 + P2 | 有效接入与撤销恢复闭环 | 建议在 R1 后合入，非技术硬前置 | VERIFIED（2026-09-29 实机；过期/归档/旧 generation 分支为数据库证据） |
| R-Publish | F06：离线镜像清单；F13：默认测试遗漏 | P1 + P2 | 独立发布/测试补丁，可并行推进 | 无；真实离线验证需镜像和 Docker 环境 | F13 已实施；**F06 已随旧离线方案作废**（2026-09-29 决定废除现有离线实现，另行设计） |
| R3 | F07/F08：观测字段与归属；F10：开发代理 | P2 | 小范围正确性修复 | 无；不抢占接入安全主线 | IMPLEMENTED（2026-09-30）；真实 Loki 与网关路径未验 |
| R4 | F11：无效查询；F12：未调用计分实现 | P3 | 删除无效查询；核对后决定是否删未调用实现 | 引用检查及计分回归 | F11 已实施；F12 已核对，决定保留并标注状态（计划交付项），不删 |

P0 是多队或对外部署前的验收门槛；F06 是离线发行门槛，不意味着在线平台整体不能运行。F12 仅为精简候选，不设必须删除目标。

## 4. 各批次的范围与验收

### R0-A：收紧控制口

- 范围：[WireGuard handlers/config/main](../../../services/match/cmd/sysfield-access)、[控制面客户端](../../../services/match/internal/adapter/wireguard/client.go)、[部署配置](../../../deploy/compose.yaml)、[运行文档](../../operations.md)。
- 在现有部署方式内增加数据面服务鉴权，凭据与选手身份、采样器身份分开；不建立通用权限平台。
- 限制控制口可达范围，显式阻断选手隧道访问控制入口，同时保留 bridge 内控制面的合法连通路径。仅改为 loopback 可能破坏当前控制面访问方式，需要一起验证。
- 移除自动生成私钥时输出明文私钥的日志；保留不包含秘密的操作提示。
- 客户端、服务端和配置同步更新；不保留匿名兼容回退。
- [x] 无凭据、错误凭据不能注册或删除 peer，合法控制面请求成功。（handler 层回归）
- [x] 隔离网络测试确认选手侧不能修改 peer，控制面仍可正常签发接入。（实机：选手从隧道内到不了数据面控制口 100.64.0.1:<控制口>；同一轮运行中控制面正常签发并打通了 3 个赛题）
- [x] 配置缺失时明确失败，日志不包含私钥或服务秘密。（控制口凭据与数据面私钥缺失均为启动错误；私钥日志已移除）

### R0-B：限制 E2E 清理范围

- 范围：[Makefile](../../../Makefile)、[E2E harness](../../../tests/e2e/harness/stack.py)、[Python 测试](../../../tests/python)。
- 移除按全部 cf- 资源全局删除的兜底逻辑；使用明确的测试运行记录或所有权标识。无法确认归属时不删除。
- [ ] Docker 命令替身测试同时提供普通比赛和测试资源，只删除指定测试资源。
- [ ] 无测试项目时不会清理普通比赛；重复清理安全；资源查询失败不会扩大删除范围。
- [ ] 在一次性环境验证真实命名匹配；不使用共享比赛主机测试破坏命令。

### R1：唯一地址与目的网段 ACL

- 范围：[core/access](../../../services/match/internal/core/access)、[app/access](../../../services/match/internal/app/access)、[AccessStore](../../../services/match/internal/adapter/postgres/access_store.go)、[WireGuard adapter](../../../services/match/internal/adapter/wireguard)、[数据面](../../../services/match/cmd/sysfield-access)、[追加迁移](../../../services/match/migrations)。
- 推荐复用 PostgreSQL 持久化分配并约束唯一。最低要求是同设备的有效 peer 地址无歧义、冲突时拒绝覆盖。明确重复 grant/provision、多 peer、释放和地址耗尽行为。
- 在现有注册协议中区分 peer 隧道源地址与被授权的环境目的网段。数据面只接收地址/网段，不引入 campaign/team 业务概念。
- 在服务端应用默认拒绝、按授权网段放行的规则；保留管理面隔离和必要回程。撤销同步清理授权。
- 旧租约、地址和缓存包必须有显式迁移/失效方案；不在升级时悄悄改变客户端地址，也不能恢复旧的冲突映射。迁移前保留备份，迁移仅追加。
- [x] 将已复现的碰撞样例转成回归测试；并发分配、重复操作和地址耗尽均有覆盖。（真实 PostgreSQL：32 并发分配、池耗尽、冲突拒绝）
- [x] A 队仅能访问自己环境；改客户端路由后仍无法访问 B 队和管理面。（实机跨队：放宽 AllowedIPs 与配套 ip rule 后仍到不了 B 队环境，也到不了数据面控制口。管理网段 172.16.0.0/12 的实机报文用例已写好但**尚未执行**：新增探测目标取 compose 网络里 cyberfieldd 的真实地址与端口，并先在宿主机上确认该地址:端口可达，避免因目标本就不存在而假通过）
- [x] reset/切题后旧授权不残留；注册或撤销部分失败时不产生过宽放行。（实机验证切题回收旧环境：active=1、gone=2；旧授权清理与部分失败补偿为数据库/单元证据）
- [x] 在目标部署使用的防火墙路径上实际测试，不以规则字符串快照代替网络隔离验证。（实机 DOCKER-USER/FORWARD/INPUT 路径，与单机部署同一形状）

### R2：有效接入与撤销恢复

- 范围：[access 后台逻辑](../../../services/match/internal/app/access)、[AccessStore](../../../services/match/internal/adapter/postgres/access_store.go)、[provision](../../../services/match/internal/app/provision/service.go)、[控制面后台循环](../../../services/match/cmd/sysfield-match/main.go)。
- 从持久化的有效租约、地址和授权信息恢复 peer。现有租约和经校验的接入包也可支持最小恢复，不必为此先建设新分配系统；独立实现仍须拒绝冲突。
- 撤销/过期逐项继续并汇总错误，检查每轮与单项超时，避免首个失败拖延整个批次。
- 地址释放必须与实际撤销确认一致，避免失败 peer 仍有效时地址被重新分配给另一队。
- [x] 仅重启 WireGuard，已有有效接入可恢复；测试使用固定服务器身份。（实机：E2E compose 固定私钥，重启后同一份 wg0.conf 恢复，flag 未变）
- [x] 已撤销、过期、归档或旧 generation 的 peer 不会被恢复。（撤销为实机验证；过期/归档/旧 generation 为真实 PostgreSQL 集成证据）
- [x] 覆盖恢复读有效状态后立即撤销，以及注册成功但响应丢失的交错。（替身级：共享 mutation 锁 + 注册前后各重读一次 + 回撤未确认删除）
- [x] 第一个撤销失败不阻止后续项，下一轮可继续完成；重复对账不产生重复放行规则。（替身级 + 数据面空操作回归；单项限时与独立轮预算）
- [x] 接入包与数据面状态一致，不把反复下载同一个失效缓存作为恢复方式。（实机：全程未重新 provision）

### R-Publish：发布与测试入口（F06 已作废）

- F13 已实施：默认模块测试纳入 `tests/e2e/unit`，CI 使用有效的 e2e-allinone 入口。
- F06（离线镜像清单）**作废**：2026-09-29 决定不再沿用现有离线实现，离线能力另行设计。原 `scripts/offline_bundle.py`、`deploy/offline/`、清单、离线用例与文档已从仓库删除；随之一并撤销的是"离线发行"这条验收项本身，而不是把它算成已修。
- 作废**不覆盖**的遗留问题：`campaigns/scenarios/test-L3-tree-alpha` 与 `test-L3-five-tier` 的 `sysbox_image` 引用 11 个 `cvelab-runtime-<CVE>-<hash>:latest` 并钉了 sha256，全仓库没有任何构建或导入来源，本机与任何 registry 上都不存在。这是赛题侧的环境供给缺口（与打包无关），必须在 L3 场景可用于交付之前解决。

### R3/R4：局部正确性与精简

- F07：明确识别事件字段，覆盖同一 JSON 含事件及 node_name 等元字段的情况。
- F08：修正归属定位时保留旧文件可发现性，不因重命名路径丢失现有数据；不顺带建设通用归档平台。
- F10：对齐 [Vite](../../../apps/match/vite.config.ts) 与 [Nginx](../../../deploy/nginx.conf) 的观测代理，验证请求到达正确服务。
- F11：删除 [scoring Submit](../../../services/match/internal/adapter/postgres/scoring_store.go) 中未使用的 prior 查询，保留事务和唯一约束。
- F12：核对生产与测试引用后再决定删除；不为使用动态计分抽象而改变当前固定计分。
- [ ] 每个改动有对应回归证据，避免仅为命名或目录美观扩大 diff。

## 5. 并行与发布门槛

- 可并行：R0-A、R0-B、R-Publish。R0-B 与 R-Publish 都涉及 Makefile，合入时需协调。
- 推荐顺序：本轮源地址 ACL 最终验收需地址唯一；R2 建议在 R1 后合入以减少返工，但可独立实现并处理冲突。F09 的错误隔离可独立修复。
- 应同批验收：WireGuard adapter、数据面协议、配置和鉴权一起更新；地址、ACL、撤销和恢复跨批次但必须联合回归。
- 数据库变更必须追加迁移，并在一次性 PostgreSQL 上验证。普通 go test 跳过 DB 用例不算完成。
- 网络验收只在专用测试环境进行；现有 E2E 会使用宿主网络设施，不与实际比赛并行执行。
- 回退不能静默恢复匿名控制口、全段放行或存在冲突的 peer；若无法安全回退，应暂停接入并修复，不以恢复不安全配置换取表面可用。

## 6. 验证基线与后续命令

截至本次审查：Go 测试/vet、前端构建和 68 个浏览器用例通过；Python 共 116 通过、1 失败；PostgreSQL 包有 51 个用例跳过，make test-db 被 Docker socket 权限阻断。高风险网络行为尚未实机验收。详情见 [验证记录](../reviews/repository-review.md)。

修复后按修改范围运行：

    go test ./... -count=1
    go vet ./...
    go test -race ./internal/app/access ./internal/app/provision ./cmd/cyberfield-wg
    python3 -m pytest tests/python tests/e2e/unit -q
    npm --prefix web run build
    npm --prefix web run test:browser -- --workers=4

以下操作仅在专用环境执行，不把命令列出等同于已经执行：

    make test-db PROJECT=cyberfield-review
    make e2e-allinone

新增的隔离/重启用例必须接入相应测试入口；当前已有 E2E 全绿不能替代这些新增行为的验收。

## 7. 跟踪规则与范围控制

批次状态使用 PLANNED → IN_PROGRESS → IMPLEMENTED → VERIFIED；IMPLEMENTED 仅表示代码完成，VERIFIED 必须附验收结果。R4 保持 CANDIDATE，直到确认值得删除。问题编号 F01–F13 在详细审查清单中保持稳定，修复提交和证据回填两份文档。

当前修复分支为 fix/access-control-and-e2e-cleanup。R0-A、R1、R2 已在隔离栈上完成实机验收（见文末验收记录），标为 VERIFIED 的项都附了证据来源；证据只到数据库或替身层的验收项已在括号内注明。R0-B 仍未做真实破坏性操作验收。不给出无测量依据的完成度百分比。

以下事项不纳入本轮：OTel、对象存储、通用归档注册中心、自动防守评分、Manager 集成 SDK、微服务拆分、多控制面高可用。若有新的明确需求，再单独评估；[部署图](single-host-deployment.md) 中的可选组件不代表实施承诺。


## 8. 首批实施记录（2026-09-28）

- R0-A：专用 WireGuard 控制 Bearer 凭据、常量时间比较、拒绝重复 Authorization、保护全部控制接口（health 除外）；客户端不跟随重定向；隧道进入宿主 INPUT 的流量被拒；不再输出自动生成的私钥。
- 配置：生产与 E2E 两端同步配置 CYBERFIELD_WG_CONTROL_TOKEN；E2E 每次运行独立生成；离线样例及验证同步更新。升级步骤与维护窗口限制见运行指南。
- R0-B：只查询严格匹配生成格式的 E2E Compose 项目及其 project 标签资源；所有清单读取成功后，先正常 stop 再 rm。无归属标签的 Sysbox 资源保留并提示人工按精确拓扑处理，不再声称一条命令能清完所有残留。
- F13：默认模块测试包含 E2E unit；CI 使用有效的 e2e-allinone 入口，并显式选择已安装的 Python。
- 修复测试均先观察失败，再实施修复；控制面 adapter 到数据面 handler 的 HTTP 往返已覆盖。独立代码复核指出的强杀跳过防火墙清理问题已修正并补测试。
- 状态限制：F02/F03/F04/F06/F09 仍待后续批次；R0 的实机网络验收尚未执行。

### 已提交变更与最终验证

- cd139b3：WireGuard 控制口鉴权、隧道到宿主隔离、配置与离线凭据脱敏。
- 56e1452：按测试项目标签安全清理、正常停止后删除、CI/模块测试入口修正。
- 最终回归：go test ./... -count=1、WireGuard command/adapter 的 race、go vet ./... 均通过；生产和 E2E Compose config --quiet 通过。
- Python 模块与 E2E unit 合计 123 通过、1 失败；唯一失败仍为 F06 场景镜像清单缺失，未跳过或修改该校验。
- PostgreSQL 实机测试及真实 WireGuard/Sysbox 网络验收未执行；不得把 mock/HTTP 测试通过当成 F02 或 F04 已解决。没有部署到实际平台，也没有推送远端。

## R1 实施记录（2026-09-29，Asia/Shanghai）

- 复用 access_leases，追加地址、generation、目的网段；advisory lock 和部分唯一索引保证未释放地址唯一。先预留再注册，失败补偿确认删除后才释放。
- 数据面内部协议升级为 v2，拒绝旧注册协议；未知删除路由的 404 不视为删除成功，防止混部署时误释放地址。
- 为现有 wireguard-go TUN 增加双向 IPv4 地址/目的网段/到期过滤，未引入每个 peer 一组 iptables 规则或新进程。IPv4 options/IPv6 明确拒绝。
- 服务端检查同地址不同公钥冲突；同进程撤销公钥保留禁止重新注册的记录，阻止迟到注册。策略删除先于 UAPI 删除，删除失败仍拒绝双向数据。
- F09 同时移除了快速失败即终止本轮的行为；每项错误聚合，未确认 peer 可重复撤销。整轮超时下的公平性当时未处理，已由 R2 的单项限时与独立轮预算补齐，真实规模验收仍未执行。
- R2 自动恢复当时仍未实现，见下文 R2 实施记录。没有自动修改历史 live peer，迁移要求先以旧控制面完成撤销确认，迁移仅追加并保留原校验和。
- 独立代码复核发现的返程缺口已通过红→绿测试修复。地址池并发和迁移保护在独立 tmpfs PostgreSQL 上验证；正式比赛网络未被修改。

本批验证：go test ./... -count=1、相关包 race、go vet 均通过；一次性 PostgreSQL 完整 repository 测试通过（含新池耗尽用例）。这是数据库与本机过滤器验证，不替代真实 WireGuard/Sysbox 隧道验收。

## R2 实施记录（2026-09-29，Asia/Shanghai）

- 控制面新增按轮对账：周期性重读持久化租约，把仍有效的 peer 按原公钥、原隧道地址、原授权网段和原到期时间重新注册到数据面。恢复不生成密钥、不分配地址、不重建接入包，因此选手用手里的接入包重连即可，不需要重新 provision。数据面固定私钥仍是前提，缺失时每次启动生成新身份，恢复无从谈起。
- 资格判断同时落在查询与调用方：撤销/过期/已确认注销、assignment 非 active 或非 ready、generation 变更、比赛非 open 或窗口外的租约都不进入候选；候选只是提示，每一条在注册前重新读取。
- 交错处理：注册前后各读一次租约，注册与撤销/过期共享同一把进程内锁；注册成功但响应丢失时保留租约（重放幂等，撤销反而会作废选手仍在用的接入包），重新读取发现租约已失效时回撤刚注册的 peer 并按撤销路径确认注销后才释放地址。真实隧道上的注册超时与撤销并发仍未实机验收。
- 数据面把未变更的重放视为空操作：同公钥、同地址、同网段、同到期的重复注册不再写设备。否则每轮重放都会先移除该 peer 的过滤授权再重写，等于给每个在线队伍周期性丢包，且一旦该轮 UAPI 失败，授权会一直缺失到下一轮成功。
- 身份前提落到配置层：留空 `CYBERFIELD_WG_PRIVATE_KEY` 从「生成临时身份并打一行日志」改为启动错误，compose 同步改用必填插值。离线部署路径本来就要求该变量；改前只有生产 compose 与直接运行进程会静默使用临时身份，使本批的恢复能力在默认部署下完全不生效。一次性自测需要临时身份时用 `CYBERFIELD_WG_ALLOW_EPHEMERAL_IDENTITY=true` 显式选择。
- 恢复按轮自身周期 `CYBERFIELD_ACCESS_RECOVERY_INTERVAL`（默认 30s）运行，与 5s 的收敛循环分开；未在时限内跑完的轮次从上次中断的 peer 之后继续，避免尾部 peer 长期饿死。
- F09 的逐项继续与错误聚合在 R1 已修复；本批补的是恢复路径同样不因单个 peer 失败而终止。
- 单项超时：撤销与过期清理的每一项各自限时 2s，两个清理循环各自获得独立的 10s 轮预算（原先共享一个窗口，过期轮拖慢会让撤销重试无预算可用）。数据面停止响应时，第一项不再吃掉整轮，后面的项仍被尝试；被截断的项安全可重试，因为 RevokeLease 已在一个事务里标记了该 assignment 的全部 peer，未确认注销的 peer 仍会被 pending 扫描处理。
- 测试：app/access 用替身覆盖恢复、失效跳过、恢复中撤销、注册响应丢失、重复重放、轮次中断后续跑，以及单项超时下后续项仍被尝试；数据面覆盖重复注册不写设备、授权变化仍写设备；新增 PostgreSQL 集成用例覆盖上表全部失效条件，并断言恢复读出的字段与租约写入值一致。既有用例的租约清理已补齐，套件不再依赖执行顺序。

本批验证：go test ./... -count=1、cmd/cyberfield-wg 与 app/access、adapter/wireguard、adapter/postgres 的 race、go vet 均通过；make test-db 在一次性 PostgreSQL 上完整通过。真实 WireGuard 隧道上的「仅重启数据面即恢复」尚未验收，因此 R2 记为 IMPLEMENTED 而非 VERIFIED；本批同样没有部署或推送。

### R2 独立复核结论与修正（2026-09-29）

复核在锁序、数据面空操作、恢复 SQL、组装与轮次上界四类均未发现问题，另指出一处真实缺陷与若干边界：

- 已修（复核发现，先写失败用例再修）：回撤路径在数据面删除失败时仍调用 MarkDeregistered，等于未确认注销就释放地址——数据面仍持有该 peer，地址被分配给下一队后其注册会被数据面以冲突拒绝，且已标记 deregistered 的行不再进入待注销扫描。现改为只在删除确认后释放，失败时保留 revoked 待重试；同时补上「数据面删除失败不得释放地址」的回归用例，并让替身数据面真正表达删除失败（此前它忽略该错误，所以缺陷不可见）。
- 已修（复核发现）：恢复周期此前只拒绝非正数，接受 1ms 之类的值，会把整轮重放变成争抢同一把操作锁的忙循环；现要求不低于 1s。
- 已修（复核发现）：被跳过的轮次此前静默返回，若某个持锁操作永不返回，恢复会永久停摆且日志中没有任何痕迹；现返回并记录 `previous round has not finished`。
- 已修（复核发现）：`run()` 中启动恢复 worker 与给它装配操作锁这两行此前没有任何测试覆盖，删除后全绿；现加源码级断言，并做了删除注入验证。
- 已修（复核发现）：`TestRecoveryRetriesAmbiguousRegistrationWithoutRevokingValidLease` 的长度断言在修复前后都成立（失败的首次注册已把 peer 写入替身），改为断言实际重试次数。
- 复核确认但不改：`ReconcileRevocations` 的单项预算包含等待 mutation 锁的时间——这是有意的，预算要覆盖单项对整轮的全部占用；恢复路径的 `TryLock` 与操作锁本身不感知 context，唯一暴露面是持锁操作无限阻塞，已由上面的日志覆盖。
- 复核确认但不改：恢复查询不重复 `GrantAccess` 的 `Observe`，因为放弃 topology 的两条提交（destroyed/abandoned）在同一事务里写入终态并释放子网，而这些终态都被查询拒绝；已在 SQL 注释中写明该依赖。
- 证据分级更正：`TestChangedDestinationsReconfigurePeer` 在修复前也通过，它是防止空操作过宽的守卫，不作为缺陷证据；真正红→绿的是 `TestRepeatedRegistrationPreservesLiveDeviceState`（复核用 `git archive HEAD` 影子验证过）。

### R2 实机验收用例（2026-09-29）

复核指出 `tests/e2e/` 没有任何重启/恢复用例，验收项因此没有自动化载体。已补：

- `e2e-allinone` 新增 `test_handed_out_access_survives_a_data_plane_restart`：开赛后选手激活一个 assignment、领取接入包并真实读回 flag，然后只重启 cyberfield-wg。验收点是同一份 wg0.conf 重新通（全程不再 provision），且 flag 与重启前一致——flag 变化就说明环境被重建而不是恢复。
- 负向对照：控制面撤销该租约后再重启一次数据面，等待超过恢复周期，同一配置必须读不到 flag。环境此时仍然在线，所以失败只可能来自 peer 缺失。
- 配套：`Stack.restart_data_plane()`（只重启数据面并等 health，避免把容器启动当成数据面就绪）、`ReferenceContestant.connect()/read_flag()`（只取一份凭据，不跑完整解题）、E2E compose 把 `CYBERFIELD_ACCESS_RECOVERY_INTERVAL` 设为 2s 以限定用例时长；`APIClient` 的 CSRF 头扩展到所有写方法（服务端本来就要求，此前只有 POST 带）。
- 覆盖是替身/单元级：新增用例在 `tests/e2e/unit` 有 5 个（重启调用序列、health 轮询与放弃、connect 不触发利用、read_flag 不做 provision），另有 allowed_subnets/widen_allowed_ips 与 reachability 的单元覆盖；实机结果见文末验收记录。

首次实机运行（2026-09-29，本机隔离栈，`sudo make e2e-allinone`）：

- R2 的三条实质断言**在真实组件上全部通过**：重启前凭据可用；只重启 cyberfield-wg 后同一份 wg0.conf 恢复读到同一个 flag（环境未被重建）；撤销该租约后再重启并等过恢复周期，同一配置读不到 flag。数据面重启是同步的、重启后先等 health，peer 只存在于进程内存，所以恢复只能来自控制面重放。
- 该次运行整体仍判 FAILED：用例自身在收尾调 `flow.archive()` 时缺 `flow.wait_ready()`，流程状态机报 `invalid state: expected ready, got opened`。这是用例编排缺陷，不是产品缺陷；已修正，复跑 4 个用例全绿（见文末验收记录），R2 记为 VERIFIED。
- 已过期的归档/旧 generation 分支仍只由真实 PostgreSQL 集成用例覆盖，E2E 只覆盖了撤销分支。
- 运行后宿主无残留：无 cfwg0、无 E2E 容器与网络。

同时发现一个**覆盖缺口并已补**：E2E 此前没有任何跨队可达性断言（PR #24 做的是把选手移进 network namespace 以免污染宿主路由，不是隔离验证），所以 R1 的「A 队仅能访问自己环境；改客户端路由后仍无法访问 B 队和管理面」在本轮运行中没有被覆盖。新增用例 `test_widened_tunnel_reaches_only_its_own_environment`：先证明 B 能到达自己的环境（否则「A 到不了 B」可能只是因为 B 从未起来），再把 A 的配置按选手改配置的方式同时放宽 `AllowedIPs` 与配套 `ip rule` 行，声明 B 的网段和数据面自身地址 `100.64.0.1/32`，然后断言 A 仍只能到达自己的环境、到不了 B 的环境、也到不了数据面控制口。两半必须同时改，只放宽 `AllowedIPs` 会因缺路由而让断言假通过。已随复跑执行并通过。

再补一条跨队 **API** 权限用例 `test_contestant_cannot_act_on_another_teams_assignment`：A 的浏览器 session 打 B 的 assignment（activate / provision / progress / submit）必须全部 403，且不得给 B 计分；同一批调用打在 A 自己的 assignment 上必须不被 403（否则「全是 403」也能骗过断言）。之所以要单独测：浏览器队伍的守卫 `requireContestant` 只验「是某队 session 且不是 agent token」，**不比对路径里的 assignment 归属**，归属检查全在 handler（package/activate）和 scoring store（submit/progress）里，这几处是承重的，而此前没有任何跨队断言覆盖它们。该用例不激活 assignment，因此不产生环境，只花数秒。agent token 那条分支在守卫里做 bounds 比对，仍缺一条专门的跨队断言（需要真实 agent token，即活接入包）。

## 9. 实机验收记录

2026-09-29，本机隔离栈，`sudo env "PATH=$PATH" make e2e-allinone PYTHON=python3`，**4 passed in 284s**（唯一 mock 是 UAAA OIDC 上游；PostgreSQL、Sysbox、WireGuard 数据面、数据面防火墙路径、赛题容器、接入包、提交与计分都是真实实现）。固定私钥 `CYBERFIELD_WG_PRIVATE_KEY` 写在 `tests/e2e/compose.yaml`。

| 用例 | 覆盖的验收项 |
|---|---|
| `test_reference_contestant_solves_and_scores` | 比赛全流程：发布 3 个赛题 → 建赛加 2 队 → 开赛 → 收敛 → 签发接入 → 真实隧道内利用 → 计分恰好 300 → 切题回收旧环境（active=1、gone=2）→ 错 flag 被拒 → 排行榜与历史一致 → 归档清理无残留 |
| `test_handed_out_access_survives_a_data_plane_restart` | R2：只重启数据面即恢复（flag 不变）、撤销后不复活、全程不再 provision |
| `test_contestant_cannot_act_on_another_teams_assignment` | R1：跨队 API 权限（4 个 assignment 级接口全 403，且不给对方计分） |
| `test_widened_tunnel_reaches_only_its_own_environment` | R1：放宽客户端路由后仍到不了 B 队环境；R0-A：隧道到不了数据面控制口 |

运行后宿主无残留（无 cfwg0、无 E2E 容器与网络），数据面进程退出时清理自己的 iptables 规则。

**这套验收不覆盖**：R0-B 的真实破坏性清理命名（仍只有命令替身证据）；Docker 管理网段 `172.16.0.0/12` 两条规则的实机报文验证；已过期/已归档/旧 generation 分支的实机验证（只有真实 PostgreSQL 证据）；agent token 的跨队断言；生产默认 30s 恢复周期与数据面慢于单项 2s 预算时的时序（E2E 用 2s）；多控制面与离线打包安装路径。
