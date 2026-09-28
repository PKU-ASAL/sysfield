# CyberField 架构 Review 与修复优先级

- 日期：2026-09-28
- 审查基线：`8a973ff`
- 文档状态：已完成严格复核；R0-A/R0-B 已在修复分支实施，真实网络验收待完成。
- 适用范围：当前单控制平面部署及现有比赛、接入、清理、发布链路。
- 详细证据与问题编号：[仓库实施审查与跟踪](../repository-review.md)。本文件维护架构取舍、依赖与交付顺序，问题复现证据仍以该清单为准。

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
| R0-A | F01：控制口无鉴权、隔离不完整；私钥日志 | P0 | 独立安全补丁 | 无 | IMPLEMENTED；网络验收待完成 |
| R0-B | F05：E2E 清理误删范围 | P1，破坏性操作 | 独立清理补丁，可与 R0-A 并行 | 无 | IMPLEMENTED；替身测试通过 |
| R1 | F03：地址碰撞；F02：服务端缺少目的 ACL | P1 + P0 | 同一批次，先唯一分配再实现并验证 ACL | 协议需协同更新，可独立开发 | PLANNED |
| R2 | F04：重启无法恢复；F09：撤销/过期首错即停 | P1 + P2 | 有效接入与撤销恢复闭环 | 建议在 R1 后合入，非技术硬前置 | PLANNED |
| R-Publish | F06：离线镜像清单；F13：默认测试遗漏 | P1 + P2 | 独立发布/测试补丁，可并行推进 | 无；真实离线验证需镜像和 Docker 环境 | F13 已实施；F06 未修复 |
| R3 | F07/F08：观测字段与归属；F10：开发代理 | P2 | 小范围正确性修复 | 无；不抢占接入安全主线 | PLANNED |
| R4 | F11：无效查询；F12：未调用计分实现 | P3 | 删除无效查询；核对后决定是否删未调用实现 | 引用检查及计分回归 | CANDIDATE |

P0 是多队或对外部署前的验收门槛；F06 是离线发行门槛，不意味着在线平台整体不能运行。F12 仅为精简候选，不设必须删除目标。

## 4. 各批次的范围与验收

### R0-A：收紧控制口

- 范围：[WireGuard handlers/config/main](../../cmd/cyberfield-wg/)、[控制面客户端](../../internal/adapter/wireguard/client.go)、[部署配置](../../deploy/cyberfield/docker-compose.yaml)、[运行文档](../operations.md)。
- 在现有部署方式内增加数据面服务鉴权，凭据与选手身份、采样器身份分开；不建立通用权限平台。
- 限制控制口可达范围，显式阻断选手隧道访问控制入口，同时保留 bridge 内控制面的合法连通路径。仅改为 loopback 可能破坏当前控制面访问方式，需要一起验证。
- 移除自动生成私钥时输出明文私钥的日志；保留不包含秘密的操作提示。
- 客户端、服务端和配置同步更新；不保留匿名兼容回退。
- [ ] 无凭据、错误凭据不能注册或删除 peer，合法控制面请求成功。
- [ ] 隔离网络测试确认选手侧不能修改 peer，控制面仍可正常签发接入。
- [ ] 配置缺失时明确失败，日志不包含私钥或服务秘密。

### R0-B：限制 E2E 清理范围

- 范围：[Makefile](../../Makefile)、[E2E harness](../../tests/e2e/harness/stack.py)、[Python 测试](../../tests/python/)。
- 移除按全部 cf- 资源全局删除的兜底逻辑；使用明确的测试运行记录或所有权标识。无法确认归属时不删除。
- [ ] Docker 命令替身测试同时提供普通比赛和测试资源，只删除指定测试资源。
- [ ] 无测试项目时不会清理普通比赛；重复清理安全；资源查询失败不会扩大删除范围。
- [ ] 在一次性环境验证真实命名匹配；不使用共享比赛主机测试破坏命令。

### R1：唯一地址与目的网段 ACL

- 范围：[core/access](../../internal/core/access/)、[app/access](../../internal/app/access/)、[AccessStore](../../internal/adapter/postgres/access_store.go)、[WireGuard adapter](../../internal/adapter/wireguard/)、[数据面](../../cmd/cyberfield-wg/)、[追加迁移](../../migrations/)。
- 推荐复用 PostgreSQL 持久化分配并约束唯一。最低要求是同设备的有效 peer 地址无歧义、冲突时拒绝覆盖。明确重复 grant/provision、多 peer、释放和地址耗尽行为。
- 在现有注册协议中区分 peer 隧道源地址与被授权的环境目的网段。数据面只接收地址/网段，不引入 campaign/team 业务概念。
- 在服务端应用默认拒绝、按授权网段放行的规则；保留管理面隔离和必要回程。撤销同步清理授权。
- 旧租约、地址和缓存包必须有显式迁移/失效方案；不在升级时悄悄改变客户端地址，也不能恢复旧的冲突映射。迁移前保留备份，迁移仅追加。
- [ ] 将已复现的碰撞样例转成回归测试；并发分配、重复操作和地址耗尽均有覆盖。
- [ ] A 队仅能访问自己环境；改客户端路由后仍无法访问 B 队和管理面。
- [ ] reset/切题后旧授权不残留；注册或撤销部分失败时不产生过宽放行。
- [ ] 在目标部署使用的防火墙路径上实际测试，不以规则字符串快照代替网络隔离验证。

### R2：有效接入与撤销恢复

- 范围：[access 后台逻辑](../../internal/app/access/)、[AccessStore](../../internal/adapter/postgres/access_store.go)、[provision](../../internal/app/provision/service.go)、[控制面后台循环](../../cmd/cyberfieldd/main.go)。
- 从持久化的有效租约、地址和授权信息恢复 peer。现有租约和经校验的接入包也可支持最小恢复，不必为此先建设新分配系统；独立实现仍须拒绝冲突。
- 撤销/过期逐项继续并汇总错误，检查每轮与单项超时，避免首个失败拖延整个批次。
- 地址释放必须与实际撤销确认一致，避免失败 peer 仍有效时地址被重新分配给另一队。
- [ ] 仅重启 WireGuard，已有有效接入可恢复；测试使用固定服务器身份。
- [ ] 已撤销、过期、归档或旧 generation 的 peer 不会被恢复。
- [ ] 覆盖恢复读有效状态后立即撤销，以及注册成功但响应丢失的交错。现有 HTTP Operations 锁未覆盖所有后台撤销；新恢复应与所有撤销路径协调，或重新校验并补偿，避免已确认撤销后又注册。此为拟增代码的要求，不是声称当前已有自动恢复竞态。
- [ ] 第一个撤销失败不阻止后续项，下一轮可继续完成；重复对账不产生重复放行规则。
- [ ] 接入包与数据面状态一致，不把反复下载同一个失效缓存作为恢复方式。

### R-Publish：发布与测试入口

- 范围：[offline_bundle.py](../../scripts/offline_bundle.py)、[场景镜像清单](../../deploy/offline/scenario-images.txt)、[Makefile](../../Makefile)、[Python 用例](../../tests/python/)、[E2E unit 用例](../../tests/e2e/unit/)。
- 以正式场景范围同步清单，核实缺失的 cvelab-runtime 镜像如何构建或导入；保留完整性校验。
- 将 tests/e2e/unit 纳入模块测试入口。修改 Makefile 时与 R0-B 协调编辑范围。
- [ ] Python 模块测试无失败，镜像差异检查符合正式发行范围。
- [ ] 在准备好镜像和 Docker 的环境完成一次离线打包与安装验证，记录产物版本和结果。

### R3/R4：局部正确性与精简

- F07：明确识别事件字段，覆盖同一 JSON 含事件及 node_name 等元字段的情况。
- F08：修正归属定位时保留旧文件可发现性，不因重命名路径丢失现有数据；不顺带建设通用归档平台。
- F10：对齐 [Vite](../../web/vite.config.ts) 与 [Nginx](../../web/nginx.conf) 的观测代理，验证请求到达正确服务。
- F11：删除 [scoring Submit](../../internal/adapter/postgres/scoring_store.go) 中未使用的 prior 查询，保留事务和唯一约束。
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

截至本次审查：Go 测试/vet、前端构建和 68 个浏览器用例通过；Python 共 116 通过、1 失败；PostgreSQL 包有 51 个用例跳过，make test-db 被 Docker socket 权限阻断。高风险网络行为尚未实机验收。详情见 [验证记录](../repository-review.md)。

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
    make offline-pack

新增的隔离/重启用例必须接入相应测试入口；当前已有 E2E 全绿不能替代这些新增行为的验收。

## 7. 跟踪规则与范围控制

批次状态使用 PLANNED → IN_PROGRESS → IMPLEMENTED → VERIFIED；IMPLEMENTED 仅表示代码完成，VERIFIED 必须附验收结果。R4 保持 CANDIDATE，直到确认值得删除。问题编号 F01–F13 在详细审查清单中保持稳定，修复提交和证据回填两份文档。

当前修复分支为 fix/access-control-and-e2e-cleanup。R0 已补回归测试并实施；未验证的真实网络行为不标为 VERIFIED，也不给出无测量依据的完成度百分比。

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
