# Dev 分支整体集成审查与赛题退役计划

> 历史审查记录：路径、命令与验收结论对应文档日期，不作为当前操作指南。现行文档见[文档导航](../README.md)。
审查日期：2026-10-17。基线：`dev` / `origin/dev` 的 `5c455bc97ba9f1ea5ec77f2441bd02902dd5daf8`，包含 PR #109。本文前六节保留该基线的审查发现与计划；第一、二批、第三批 CLI 及第四批 U01–U03 实施进展见文末执行记录，其他批次仍待实施。

## 范围与总体判断

覆盖后端契约与动态赛题事务、管理员和选手流程、前端交互、仓库赛题及其运行制品。延续 [2026-10-16 review](2026-10-16-dev-integration.md) 的身份、参与模型和观测存储审查。

核心架构已经基本成形，本轮没有确认需要立即回滚的 P0 问题。正式交付前优先处理赛题可交付性、场景版本选择和高影响管理操作。静态审查不能替代真实运行验收。

采用用户已批准的动态赛题契约：`committed/open` 可调整比赛赛题并向已有 Match 追加环境；固定席位和既有 Assignment 归属不可变；退休保留历史；同 revision 重导入等待旧环境 `assignment_cleanup=complete`。动态赛题本身不作为缺陷。

优先级定义：

- **P0**：已确认的越权、数据损坏或大范围不可用，立即阻断发布。本轮无确认项。
- **P1**：正式交付前完成，涉及无法运行、选错运行变体或高影响误操作。
- **P2**：下一轮完善，涉及防御性校验、契约一致性和操作可理解性。
- **P3**：后续体验优化。

“已确认”指代码或配置可直接确认；“待验证”表示尚无运行复现，不能按已证实漏洞处理。按影响排序，不沿用口头 review 中所有原始等级。

## 一、代码、契约与交付问题

### R01 · P1 · Five-tier / Tree-alpha 缺少可靠制品交付链（已确认缺口）

位置：[短名及交付提示](../../../scripts/lib.py)、[Five-tier HCL](../../../campaigns/scenarios/archive-test-L3-five-tier/sysbox/field.sysbox.hcl)、[Tree-alpha HCL](../../../campaigns/scenarios/archive-test-L3-tree-alpha/sysbox/field.sysbox.hcl)。

两题分别引用 5 / 6 个 `cvelab-runtime-*:latest` 镜像；当前仓库未提供完整、可复现的构建及 registry 获取流程。脚本仅提示“需外部镜像，交付未验收”，仍允许默认导入和建赛。缺少预置制品的主机会到 Apply 阶段才暴露失败；不能据此断言已有缓存主机也一定失败。

处理：优先列入 `archive-xxx` 退役候选，退出默认模板、批量导入和推荐建赛清单。若未来恢复，必须补齐制品来源、digest、准备流程和真实验收。

验收：默认入口不会选到退役题；显式选择退役题有清楚说明；现有已发布 revision、比赛历史和归档读取不受影响。

### R02 · P1 · 缺少统一的宿主制品预检（已确认缺口）

多数 Docker HCL 使用 tag；VM 场景依赖宿主本地 rootfs 等制品。Manufacturing 已有 digest 引用和 [images.json](../../../campaigns/scenarios/L3-manufacturing-prod/build/images.json)，但 [campaign.py](../../../scripts/campaign.py) 未统一接入镜像准备与验证流程。

处理：建赛前汇总 OCI / VM 依赖，检查目标宿主能力、制品可取得性和校验值；明确准备失败与运行失败。使用 tag 不等于已发生供应链漏洞，但不能作为可复现交付证据。预检通过也不能替代实际 Apply 验收。

验收：缺失镜像、rootfs 或 digest 不匹配时，在创建运行资源前给出明确失败项；不在日志输出凭据。

### R03 · P1 · 同名 Docker / VM 变体在管理列表中被折叠（已确认）

位置：[latestScenarioSummaries](../../../services/match/internal/adapter/httpapi/publish.go)。`test-*` 和 `vm-test-*` 多组使用相同 `metadata.name`，API 按名称只保留最新发布 revision；同时发布后，管理员无法从列表明确选择另一运行变体。

处理：区分稳定的题目身份、variant / substrate 和 revision；列表显示运行后端及交付状态。避免仅靠改显示名称维持长期版本语义。同步 API、前端类型和 consumer 测试。

验收：同时发布 Docker / VM 变体，两者均可明确选择；同变体的历史 revision 选择策略清晰，不误把最新发布变体当作唯一可用版本。

### R04 · P2 · Bundle 路径边界需要加固（待验证风险）

位置：[HTTP 发布](../../../services/match/internal/adapter/httpapi/publish.go)、[sysboxSubtree](../../../services/match/internal/app/publish/publish.go)。当前文件 map 的路径缺少统一规范校验，子树提取依赖前缀裁剪。

处理：拒绝绝对路径、`.` / `..` 路径段、反斜杠及规范化后冲突的路径；检查下游 Sysbox 的路径防御。该入口需要发布权限，目前未证明可以越界写入，不标为已确认路径穿越漏洞。

验收：恶意或歧义路径在调用 Sysbox 前失败；正常资源子目录保持兼容。

### R05 · P2 · 文档示例及当前契约有漂移（已确认）

- [competition.md](../../competition.md) 和 [campaign.md](../../campaign.md) 示例引用不存在的 `L1-web`，短名表未登记，照抄无法完成发布。换为实际保留且可交付的题目；不要静默指向不同运行后端。
- [scenarios.md](../../scenarios.md) 仍称 `metadata.yaml` 可选，而 HTTP 发布要求显式可见性，提供 metadata 时还要求 `task_low`。应列出真实必填字段及示例。
- `campaign.md` 仍有“题目清单在创建时确定”等旧措辞，需与允许后续追加环境的新契约对齐；固定席位与可变赛题清单应分别描述。
- 18 个目录与标准入口的 8 个短名不是同一支持范围；文档应明确支持、实验和退役状态。

验收：活跃文档示例均能解析；短名指向存在的非退役目录；文档不再把创建时清单与固定席位混为一谈。

### R06 · P2 · 动态赛题事务补充核验（待验证，不是已确认 bug）

位置：[用例](../../../services/match/internal/app/buildcampaign/scenario_changes.go)、[事务实现](../../../services/match/internal/adapter/postgres/scenario_changes.go)、[迁移 025](../../../services/match/migrations/025_campaign_scenario_changes.sql)。已有 campaign 锁、版本 CAS、幂等摘要、事务和历史 lineage；未发现必须推翻的设计问题。

核验现有测试覆盖，再补缺口：

- 导入 / 退休与激活、暂停、重置、报名并发时的协调和原子性。
- 同 key 同请求重试、同 key 改请求、响应丢失、旧版本冲突。
- 空 `MatchIDs` 只更新比赛 roster；部分 Match 已有该题时不重复创建。
- 退休后等待 cleanup；旧凭据、旧 flags 和旧运行身份不可复用。
- `restore` 只继承最近 lineage，objective 不重复奖励；`fresh` 排除旧成绩并重建进度。
- 历史成绩、选手隐藏、管理员审计及观测权限在退休前后一致。
- Offensive 新报名与已有 Match 补题、Adversarial 等待配对与配对后追加均符合新契约。
- OpenAPI、HTTP 状态码、前端类型和 consumer 测试一致。

验收：对真实缺口补失败用例后修复；事务测试使用 disposable PostgreSQL，并发代码使用 race 验证。

## 二、管理员与选手体验

| 编号 | 优先级 / 状态 | 问题与位置 | 处理及验收目标 |
| --- | --- | --- | --- |
| U01 | P1 / 已确认 | [比赛列表](../../../apps/match/src/features/campaigns/pages.tsx) 的归档菜单直接执行，与概览页确认流程不同 | 统一确认；说明历史保留和异步清理；请求期间禁用重复提交 |
| U02 | P1 / 已确认 | [队伍页面](../../../apps/match/src/features/participants/pages.tsx) 的 token 重生、撤销全部 session 缺少确认 | 显示影响对象、旧凭据失效或用户退出的后果；确认后执行并刷新 |
| U03 | P2 / 已确认 | 队伍添加入口未充分按 closed / archived 和时间窗限制 | 按实际 API 准入规则禁用并解释原因；后端继续作为授权依据 |
| U04 | P2 / 体验改进 | [赛题退休](../../../apps/match/src/features/campaigns/scenario-retire-dialog.tsx) 与导入涉及多个 Match | 展示影响数量、成绩策略、清理状态及 blocker 的可操作入口；已有全局移除说明保留 |
| U05 | P2 / 体验改进 | [Adversarial 导入](../../../apps/match/src/features/campaigns/adversarial-scenario-dialog.tsx) 分比赛 roster 与 Match 两步 | 保留现有说明，强化成功后的下一步；空 Match 选择不暗示已分配环境 |
| U06 | P2 / 已确认 | [重置请求](../../../apps/match/src/features/environments/reset-requests.tsx) 缺少明确空态，长 reason 使用单行输入 | 增加“暂无申请”；改多行输入，长原因可展开且不截丢原文 |
| U07 | P2 / 体验改进 | [平台账号管理](../../../apps/match/src/features/platform/admin-management-page.tsx) 邀请码缺少复制入口，暂停操作影响较大 | 增加复制、一次性展示及有效期说明；暂停确认明确当前和目标状态 |
| U08 | P2 / 体验改进 | [观测健康](../../../apps/match/src/features/platform/overview-page.tsx) 缺少显式更新时间和刷新入口 | 展示最后检查时间、刷新、耗尽时间（有可靠值时）及失败任务定位入口 |
| U09 | P2 / 体验改进 | [选手观测](../../../apps/match/src/features/contestant/observations.tsx) generation 空态只有泛化提示 | 根据服务端可知信息区分尚未采集、不可用等状态；不可推断权限原因；不可导出时禁用并解释 |
| U10 | P3 / 体验改进 | [比赛码入口](../../../apps/match/src/features/auth/pages.tsx) 密码式输入、比赛多时重复表单拥挤 | 增加显示切换、输入辅助；考虑统一加入对话框 |
| U11 | P2 / 待复现，原结论修正 | [DataTable](../../../apps/match/src/components/data-table.tsx) 曾被报告筛选后页码不复位 | 当前未禁用 TanStack 默认 autoResetPageIndex；库的过滤、排序模型会触发复位，因此不能仅凭组件未显式 setPageIndex 判为 bug。先复现高页码筛选、排序和数据缩减，仅在失败时修复 |

现有正向基础：`ResourceState` 区分加载与失败；身份切换和陈旧响应有保护；已有 skip-link / 导航焦点处理及观测导出校验。优化应沿用现有组件，不另建一套请求或权限状态。

观测健康目前尚无完整的 per-Match / per-Assignment / per-generation 证据覆盖、远端验证和已知丢失时间区间。这些是后续能力，不作为现有接口已经承诺却失效的 bug。远端保全继续遵守“只完成接口，后续调试”的范围，不在本轮扩展为上传 worker 或远端回收。

## 三、赛题清单与适配矩阵

仓库有 **18 个 bundle，不等于 18 道独立且已验收的赛题**：8 个标准短名对应的 Docker 场景、7 个 VM 变体、2 个独立 Firecracker 场景、1 个 mixed 场景。

| 标准短名 | 当前目录 | 节点 / flag 数 | 交付处置 |
| --- | --- | --- | --- |
| L1-struts2 | `test-L1-struts2-rce` | 1 / 1 | 保留候选，补制品和运行验收 |
| L2-struts2-records | `test-L2-struts2-records` | 2 / 2 | 保留候选，补制品和运行验收 |
| L2-edge-portal-records | `test-L2-edge-portal-records` | 3 / 2 | 保留候选，补制品和运行验收 |
| L3-ecommerce | `test-L3-ecommerce` | 15 / 5 | 保留候选，补制品和运行验收 |
| L3-five-tier | `test-L3-five-tier` | 5 / 1 | 首批退役候选：`archive-test-L3-five-tier` |
| L3-tree-alpha | `test-L3-tree-alpha` | 6 / 1 | 首批退役候选：`archive-test-L3-tree-alpha` |
| L3-skylark | `test-L3-skylark` | 18 / 5 | 保留候选，补制品和运行验收 |
| L3-manufacturing-prod | `L3-manufacturing-prod` | 43 / 5 | 保留候选，优先核验完整镜像准备和容量 |

“保留候选”不代表本次已验证可运行。以上节点 / flag 数来自配置审查，不代表环境中实际就绪数。

其余 10 个 bundle：

- `vm-test-L1-struts2-rce`、`vm-test-L2-edge-portal-records`、`vm-test-L2-struts2-records`、`vm-test-L3-ecommerce`、`vm-test-L3-five-tier`、`vm-test-L3-skylark`、`vm-test-L3-tree-alpha`：7 个 VM 变体，宿主制品和交付流程待验收。
- `L0-firecracker-smoke`：运行后端 smoke 用途，应与正式赛题区分。
- `L1-firecracker-web`：有针对性的 Firecracker E2E 测试路径，不能据此推断所有 VM 变体已验收。
- `mixed-test-L2-struts2-records`：混合后端实验变体，需明确支持范围。

适配情况：

- 18 个 metadata 均显式声明可见性。Manufacturing 为 `entry-only`，6 个入口节点在 HCL 中存在；其余为 `full`。
- 全部为 `contestant_observation: assignment`；没有实际 `admin-only` bundle，需保留测试并安排代表性验收。
- 静态检查未发现 canary / SLA 引用不存在节点；这不证明 flag 注入、服务探测和观测采集实际成功。
- VM / mixed 不在标准短名清单中，支持状态应显式展示，不能把“可手工导入”当作“标准交付”。

## 四、archive-xxx 渐进退役规则

采用 `archive-<原目录名>` 标注退役场景。**本节记录审查时的退役决策；首批目录重命名和入口调整已按文末记录实施，VM 候选仍待核验。**

| 当前目录 | 目标 / 决策 | 原因 |
| --- | --- | --- |
| `test-L3-five-tier` | `archive-test-L3-five-tier`，首批 | 缺少可靠镜像供应与交付证据 |
| `test-L3-tree-alpha` | `archive-test-L3-tree-alpha`，首批 | 缺少可靠镜像供应与交付证据 |
| `vm-test-L3-five-tier` | 待制品核验；不满足条件则 `archive-vm-test-L3-five-tier` | 依赖宿主预置 rootfs，需确认能否独立重建 |
| `vm-test-L3-tree-alpha` | 待制品核验；不满足条件则 `archive-vm-test-L3-tree-alpha` | 同上 |
| 其余 VM / mixed / smoke | 先标记实验或测试用途，逐项决策 | 缺少验收本身不足以证明必须全部退役 |

实施顺序与边界：

1. 建立目录状态清单：活跃候选、实验、退役；记录原因、替代项和恢复条件。
2. 首批问题场景退出标准短名、`templates`、`import --all` 和推荐 Campaign YAML；检查扫描目录的入口，不能仅靠 `archive-` 前缀期待自动排除。
3. 重命名时同步脚本、测试、文档和制品路径引用。旧短名给出明确退役说明，不静默改指另一道题。
4. 保留源文件供审计和复现；不得通过归档目录删除已发布 revision、历史 Assignment、成绩、观测、migration 或 journal。
5. 目录退役与比赛内赛题退休是两种操作。需要退休现有比赛赛题时，走已有 API、协调与 cleanup 流程，不直接改库或清理宿主。
6. 恢复活跃支持前提供可验证 digest / rootfs、完整准备步骤、flag / 接入 / 观测 / 清理验收及支持后端说明。

## 五、实施批次与验收顺序

| 批次 | 范围 | 完成条件 |
| --- | --- | --- |
| 1：交付收口 | R01、R05；登记并实施首批 archive 候选 | 默认入口不推荐不可交付题，文档示例和引用检查通过 |
| 2：发布与选择 | R04、R03 | 非法路径发布测试通过；Docker / VM 变体可明确选择；契约同步 |
| 3：运行准备 | R02 | 目标宿主缺制品可提前诊断；制品验证流程可复现 |
| 4：高影响操作 | U01、U02、U03、U04、U05 | 确认、状态限制、影响范围及重试路径的浏览器用例通过 |
| 5：流程完善 | U06–U10；U11 先复现 | 空态、复制、健康新鲜度及输入体验完善；不为未证实问题增加冗余状态 |
| 6：事务与运行验收 | R06 及代表性场景 | 数据库 / race 验证与独立主机真实 E2E 完成，记录验收组合 |

批次内先做 focused 验证；有代码变更后再按影响范围运行构建、静态检查、Go、Python、数据库及浏览器测试。纯文档或目录标注不需要无差别重跑所有运行时套件。

## 六、验证边界与遗留事项

本次是静态 review 汇总，不新增“完整测试通过”的声明。上一轮验证记录见 [2026-10-16 review](2026-10-16-dev-integration.md)，不能自动当作本基线所有新增逻辑的完整验收结果。

当前主机有运行中的 `cyberfield-demo`、Sysbox 环境和 WireGuard `cfwg0`；用户没有独立空闲验收主机及已验证 `SYSBOX_IMAGE`。没有为本次审查停止、修改或清理这些实例。

真实 Docker / Sysbox / WireGuard / Tetragon 验收仍待完成：在独立空闲主机串行执行，使用已验证且 API / agent 一致的 Sysbox 镜像，资源执行至少两个 worker。验证队伍隔离、运行制品、flag 注入、服务健康、观测归属与导出、动态退休 / 重导入及最终资源释放。模拟上游、浏览器 preview 和 disposable PostgreSQL 不能替代这些证据。


## 第一批执行清单

沿用本文已批准的设计，第一批仅实施 R01 / R05；使用 Python / pytest 和 Markdown，不修改 API、数据库或正在运行的实例。

- [x] 在 `tests/python/test_cli.py`、`test_campaign_match_cli.py` 补默认导入排除、旧短名报错、显式目录导入提示、整批建赛预检及旧比赛查询测试；先观察失败。
- [x] 在 `scripts/lib.py` 分离活跃和退役短名，名称解析返回明确退役信息；`import_scenarios.py` 默认仅列活跃模板，显式 `--dir` 归档导入提示风险。
- [x] `scripts/campaign.py` 在任何发布前解析所有名称；`scripts/scenario.py` 在镜像准备前拒绝退役名称并给出简洁错误，避免混合清单部分发布；status / down / clean 不引入新名称准入检查。
- [x] 仅重命名两个 Docker bundle，保留内部字节；更新静态场景测试和文档链接。
- [x] 更新 `docs/scenarios.md` 支持矩阵、必填 metadata 和导入边界；修正 `docs/campaign.md` / `competition.md` 的短名与动态赛题措辞。
- [x] 运行 focused pytest，再运行 `python3 -m pytest tests/python tests/e2e/unit -q`、文档链接检查和 `git diff --check`；记录结果与运行验收限制。


### 第一批执行结果（2026-10-17）

- R01：两个 Docker bundle 已分别重命名为 `archive-test-L3-five-tier` / `archive-test-L3-tree-alpha`；11 个文件逐字节与基线一致。没有修改 metadata、HCL、flags 或已发布内容。
- 默认模板及 `import --all` 现为 6 个；退役短名、旧目录名和 archive 名称不再通过名称建赛。显式 `--dir` 导入仍允许复现并显示退役提示。
- 混合清单在任何发布前拒绝退役题；历史 status / down / clean 不调用该准入检查。VM / mixed / smoke 目录本轮未移动。
- R05：修正活跃文档的 `L1-web`、metadata 必填规则、dry-run 能力范围和动态赛题措辞；新增当前 / 实验 / 退役状态说明。历史文档仅更新迁移路径引用。
- 新测试先验证原实现失败，再验证修改通过。最终 `python3 -m pytest tests/python tests/e2e/unit -q`：426 passed、3 skipped；146 个 Markdown 文件链接检查通过，6 处文档赛题引用均解析为当前模板，`git diff --check` 通过。真实运行验收仍待独立主机，不因目录归档而视为完成。
- 独立代码复核未发现本批阻塞问题，确认目录内容与基线一致。本批不包含 R02–R04、R06 或 UI 改进。

## 第二批执行清单

范围为 R04 / R03。路径在 core 统一验证，HTTP 和发布用例在外部 I/O 前使用同一规则；拒绝歧义路径而不是清洗路径后继续发布，保持 digest 对原始合法路径的语义。HTTP 另行拒绝 JSON files 对象中的重复键。

场景列表以 revision 为唯一身份，保留全部已发布版本，不再按显示名称折叠。新增可选 `substrate=docker|firecracker|mixed` 作者声明与发布时间供选择，未声明的旧版本明确显示未知，不改写数据库历史。作者声明不是运行能力预检；R02 另批处理。非归档仓库场景补充声明后再次发布会产生新 revision，归档 bundle 内容不变。

- [x] core / app / HTTP 补非法路径、合法子目录和重复 JSON 路径的失败用例；确认 publisher/store 没有调用。
- [x] 验证同名不同后端及同后端历史 revision 均保留，再修改列表投影；同步 OpenAPI、TypeScript 和 metadata 可选字段校验。
- [x] 管理目录、建赛和赛题导入显示后端与 revision / 发布时间；测试选择某一变体提交精确 revision，兼容旧 metadata。
- [x] 更新非归档 bundle 声明与文档；运行 focused 测试、相关 Go / contract、Python、前端静态检查与浏览器验收，并做独立 review。


### 第二批执行结果（2026-10-17）

- R04：core 对所有文件路径先做统一验证，HTTP 在调用发布用例前使用同一规则；发布用例在 Sysbox / 存储 I/O 前检查。拒绝绝对路径、点路径段、空路径段、反斜杠、冒号、控制字符和文件 / 目录冲突，合法路径和 digest 算法不变。
- JSON `files` 解码拒绝重复键（包含 Unicode 转义后相同的键）、非法 UTF-8 和不成对的 Unicode surrogate，避免标准解码器静默替换路径。合法中文、空格和成对 surrogate 路径测试通过。
- R03：列表保留全部已发布 revision，包括同名 Docker / Firecracker 变体和同后端历史版本。新增可选 `substrate` 及 `published_at`，同步 OpenAPI 和前端类型；旧 metadata 不推断后端。
- 目录、建赛、比赛导入及 Match 追加展示版本信息。Match 追加按精确 revision 关联目录元数据，同时保留比赛 roster 和管理员显示名称。浏览器测试验证选中 Firecracker 后提交对应 revision，不会因同名提交另一变体。
- 16 个非归档 bundle 补充作者后端声明，静态核对与工作负载节点后端一致。重新发布会产生新 revision；不更新已有数据库记录，两个归档 bundle 的全部文件仍与基线一致。
- 验证：完整 `go test ./... -count=1`、`make check`、Python 426 passed / 3 skipped；初次相关浏览器 47 passed。独立 review 提出的 Match 元数据缺失与 Unicode 替换均先复现后修复；修复后 core / app / HTTP / contract 测试及 Match / 变体浏览器 15 passed，最终 lint、format 和类型构建通过。
- 原始 `make build` 因环境 VCS 状态读取失败；使用 `GOFLAGS=-buildvcs=false make build` 通过，未更改仓库构建默认值。未运行真实 Sysbox / WireGuard / Tetragon E2E，也未把跳过的数据库集成测试视为数据库验收。本批无数据库迁移或并发执行逻辑变化。
- 独立复核已确认两个补充修复，无新增阻塞项。R02 的制品 / 宿主预检仍未实现；后端声明不证明场景可运行或已验收。后续优先实施第三批运行准备，再处理高影响管理操作。

## 第三批执行清单

R02 的首个可执行边界：当前 Sysbox 契约没有远端制品探测接口。本批实现只读目标宿主预检，要求显式 `CYBERFIELD_PREFLIGHT_HOST=local`，表示操作者确认 CLI 正在目标运行宿主执行，且使用该 Sysbox 的本地 Docker daemon / VM 制品命名空间。拒绝远程 Docker context；不自动推断 API URL 对应宿主。预检结果是检查时快照，不替代 Apply 或真实 E2E，也不覆盖绕过 CLI 的浏览器/API 建赛。

- [x] 建立仓库场景依赖清单，绑定 HCL 文件摘要；清单缺失或 HCL 改变时 fail closed，避免静默漏查动态表达式。归档题不进入清单。
- [x] 只读检查 Docker 镜像及架构、固定 RepoDigest（tag-only 明确报告未固定）；VM kernel/rootfs 流式 SHA-256、KVM 设备和 Firecracker 可执行文件。
- [x] 新增 `scenario preflight --dir`，单题及多题 up 先预检全部依赖；旧 status/down/clean 和单纯 import 不要求宿主预检。不自动 pull/build/create。
- [x] 测试缺失、摘要错误、目标不明、远程 daemon 和整批失败无发布；更新操作文档，记录真实宿主验收待办。


### 第三批 CLI 执行结果（2026-10-17）

- 新增 `scripts/scenario_preflight.py` 与 16 个非归档 bundle 的 `scenario-requirements.json`，按全部 HCL 文件摘要围栏校验依赖清单。逐项静态核对当前 image / kernel / rootfs 来源、架构与摘要。
- `scenario preflight --dir`、`scenario up`、`campaign up` 接入只读预检。多题在首次发布前全部检查；缺失镜像、摘要不匹配、架构不匹配、目标未声明及远程 Docker context 均失败。不执行 pull/build/create，不操作已有运行实例。
- VM 读取本地 regular file 或 HTTPS 内容做流式 SHA-256；HTTPS 校验使用 120 秒硬超时子进程，避免慢速传输绕过 socket 空闲超时。校验 KVM 字符设备、当前进程访问权限、Firecracker 文件可执行性及制品 / 宿主架构一致性。
- tag-only 镜像只证明当前缓存可用，明确报告未固定 digest。操作者必须声明 CLI 与目标 Sysbox 使用相同宿主 / daemon / 文件命名空间，不能从 API URL 推断。本批不实现远端 agent 预检、浏览器建赛门禁或自动制品准备；R02 的平台全入口覆盖及真实验收仍未完成。
- 完整 Python 回归：438 passed / 3 skipped；独立 review 发现的 HTTPS 总期限和 VM 架构问题修复后，38 项受影响定向测试通过。146 个 Markdown 链接检查及 `git diff --check` 通过。未使用真实 Docker / Sysbox / KVM，也未拉取场景镜像或下载真实 VM 制品。
- 后续：高影响管理操作可继续实施；远端/平台全入口预检须增加 Sysbox agent 能力契约后再接入，不将本地 CLI 结果视为该能力已完成。

## 第四批执行清单：高影响管理员操作

本次落实 U01–U03，沿用已有 AlertDialog / Button / Failure 与 cookie/CSRF 请求；不修改后端权限契约。归档比赛提示不可恢复、异步资源清理及历史保留。生成或重生 token 均提示旧 token 失效但已有 session 保留；撤销 session 独立可用，提示有效 token 可重新登录。提交期间防重复，失败保留确认框供重试。

- [x] 比赛列表归档增加受控确认框，概览页文案一致，closed 比赛也提供合法归档入口。
- [x] 队伍凭据生成 / 重生和 session 撤销增加目标确认；session 操作不再依赖当前页面持有 token 原文。
- [x] 队伍新增 / 导入按 committed/open 且未到关闭时间限制，确认时再检查；不阻止合法的开赛前管理员登记。
- [x] 浏览器验证取消零请求、失败重试、pending 禁止重复、刷新后 session 撤销及生命周期限制；运行前端检查与相关浏览器回归。

### 第四批 U01–U03 执行结果（2026-10-17）

- 比赛列表归档使用受控确认框；列表与概览统一描述不可重新开赛、接入撤销、异步清理及历史保留，概览补齐 closed 比赛的归档入口。
- 初次在页面“生成 token”也须确认，因为它可能替换已发放凭据；重生说明旧 token 失效但现有 session 保留。撤销 session 始终独立可用，刷新后无需先生成 token，并明确有效 token 可再次登录。
- 确认框使用同步 busy guard 防重复提交；取消零请求，错误留在原窗口支持重试，成功更新凭据或刷新列表。未修改 UI primitive API 或后端权限规则。
- 添加队伍与导入按 committed/open 且关闭时间未到控制；保留开赛前登记，打开表单后跨过关闭时间禁用提交，提交函数再次检查当前时间。UI 时间与快照只是操作提示，服务端仍是最终授权依据。
- 验证：最初 7 项新增回归在原实现失败；相关浏览器 35 passed，补齐重试、真实刷新和新建 / 导入窗口跨时限后的最终 10 项专项通过。preview 使用生产构建；TypeScript、lint、format、146 个 Markdown 链接检查和 `git diff --check` 通过。重试测试曾因 mock 始终返回失败而失败，改为首次失败 / 第二次成功后验证通过。
- 独立代码 review 未发现实现阻塞项；无真实比赛操作。本轮未重跑后端或运行时测试，因只改前端和说明文档。U04/U05 动态赛题影响范围与后续 U06–U10 体验项仍待实施。

## 第四批补充：U04 / U05 动态赛题影响预览

- [x] 移除前从 Match 清单统计当前环境，排除退休历史；明确整场比赛范围、成绩 keep/hide、选手访问终止、管理员历史保留及异步清理。清单加载中 / 失败时禁止确认，不把未知视为零影响。
- [x] 服务端返回 blocker 后提供精确 Assignment 环境详情链接；不根据前端列表猜测 active/resetting/suspending 状态。清理中版本提供环境列表入口。
- [x] Offensive 分开显示 roster 新版本数与所选 Match 新增休眠环境数；未选 Match 时明确仅供后续报名。Adversarial roster 导入明确不创建环境，提供对局管理下一步，Match 追加明确其他对局不变。
- [x] restore/fresh 说明最近进度、成绩及重置用量继承、目标去重、旧历史对选手隐藏与管理员审计保留；成功通知提醒 Adversarial 继续分配环境。提交期间隐藏新增导航链接，避免丢失操作结果。

初始三个新增回归在原实现失败，修改后相关浏览器 39 passed；TypeScript、lint、format 检查通过。独立 review 核对了 backend scenario_changes，未发现语义阻塞项；指出的 pending 导航退出问题已修正。没有修改接口、数据库或运行中实例；影响数是当前快照，最终准入及清理完成仍由服务端判断。

导航补充后的最终 8 项定向浏览器测试通过。并行构建时 lint 曾遇到 Vite 临时配置文件被删除的 ENOENT；构建结束后单独重跑 lint 通过，未修改规则或忽略配置。文档链接和 diff 空白检查通过。

## 第五批体验完善：U06–U08

- [x] U06：重置申请增加成功空态，多行原因输入保留 2000 字符限制；超过 160 字符的历史原因可展开读取完整内容并保留换行。失败读取不显示空历史。
- [x] U07 核心项：邀请码复用 CopyValue 提供复制及失败回退，保留服务端绝对到期时间并明确刷新 / 离页后不可恢复原文。账户批准 / 暂停显示目标及状态转换，确认后执行；暂停文案严格限定浏览器比赛权限和用户凭据，不承诺撤销现有 WireGuard lease。
- [x] U08 现有字段：观测健康提供独立手动刷新、最后成功获取时间、采集源检查时间和容量耗尽估算。null / 缺失 / 非有限 / 负值显示暂无可靠估算，不解释为无限容量；刷新失败继续显示错误及重试入口。

验证：初始 3 项新用例在旧实现失败。账户批准既有测试同步新增确认步骤后，相关浏览器 13 passed，覆盖空态、多行、长原因展开、邀请码入口、暂停取消零请求、批准、健康刷新、缺失估算及刷新失败。生产 preview 构建、TypeScript、lint、format、146 个文档链接与 diff 检查通过；独立 review 无阻塞项，建议的暂停文案已收窄。

尚未完成：邀请码动态到期倒计时；观测维护任务详情 API / 可操作链接及 per-environment 证据覆盖（现有接口未提供）；U09 选手观测空态、U10 比赛码输入体验；U11 分页待复现与 R06 事务补充核验。没有修改后端授权、数据库或运行中实例。

## 第五批补充：U09 / U10 选手体验

- [x] U09：观测代次列表提供手动刷新；成功空列表解释信息边界，不推断未采集、清理或权限原因。无有效选择、加载中或读取失败时禁用导出；所选代次不在新列表时提示重新选择。事件时间窗口为空不等同完整归档为空。
- [x] U10 基础输入：比赛码按 user/campaign 独立显示或隐藏，支持正常粘贴，关闭自动大写和拼写检查；说明提交忽略首尾空格。客户端 trim 与服务端已有准入规范一致，比赛码本身不持久化。

不新增统一加入对话框，保留已有报名和等待配对流程。独立 review 指出的轮询卸载事件视图问题已修正：刷新期间保留事件视图，目录失败或选中代次消失才隐藏，导出仍要求最新成功列表。邀请码动态倒计时、统一加入对话框、U11 分页复现及 R06 事务核验仍待后续处理。

验证：空态与比赛码显示切换用例在旧实现失败；修复后登录 / 观测相关 25 项通过。独立 review 发现的轮询卸载问题修复后，最终观测 10 项通过，新增测试确认刷新期间和完成后历史事件保持展开且不重复读 stream。生产 preview 构建、TypeScript、lint、format、146 个文档链接及 diff 检查通过。首次 preview 曾因 TypeScript 可空数据访问未通过，已修正并完成构建验证。未修改后端授权或真实运行资源。

## R06 / U11 补充核验（2026-10-17）

本轮未发现需修改生产代码的缺陷，仅补充数据库与浏览器回归证据。

### U11：原分页疑点未复现

新增 `web/tests/table-pagination.spec.ts`：25 条队伍数据进入第 3 页后筛选为 1 条，自动回到第 1 页；清除筛选后在高页码排序，自动回到第 1 页；刷新后数据缩减到 2 条也回到有效页。生产 preview 浏览器用例通过，沿用 TanStack 默认 autoResetPageIndex，不增加手工分页状态或副作用。原报告中“确定存在分页 bug”的表述撤回，本项按已验证行为收口。

### R06：数据库事务与重放边界

已有用例覆盖退休 / 激活竞争、退休事件失败回滚、reset 阻塞和待审批取消、cleanup 前禁止重导入、restore/fresh 成绩与运行身份、closed 比赛退休清理恢复及迁移回填。本次增加：

- 同一版本、同一 key 的并发导入都返回同一结果，只产生一份操作、环境与事件；不同 key 竞争同一版本仅一个成功，另一方版本冲突。
- Offensive / Adversarial 空 MatchIDs 仅更新 roster；后续为部分已存在的目标追加时不重复创建已有环境。
- 导入事件失败后 roster、Assignment、Match membership、版本和幂等操作均回滚；同请求重试与成功后的 replay 正常。
- restore 与 fresh 重导入均拒绝旧 Assignment flag；新身份 flag 的去重 / 计分仍符合各自策略。

执行 `make test-db GOFLAGS=-race` 两次：首次验证并发 / 空目标 / 重叠目标，补齐回滚和旧 flag 用例后再次运行完整 PostgreSQL repository suite，两次均通过，非 skipped 数据库验证。每次使用随机 Compose 项目、临时 PostgreSQL，完成后仅清理该项目；只读复查两项目均无残留容器。没有访问已有比赛数据库或 Sysbox / WireGuard / Tetragon 实例。

独立代码 review 未发现新增阻塞问题；前端 lint / format 与 diff 检查通过。以上不声称覆盖所有并发交错，也不替代真实运行验收。尤其完整 reset / pause / import 跨运行时交错和远端 agent 行为仍需隔离主机验证。

## 后续范围决策（用户确认）

- **邀请码动态倒计时、统一比赛加入对话框**：暂不实施。当前绝对到期时间、复制、显示 / 隐藏和比赛码提交流程已经可用；后续若比赛数量增多，再单独评估加入对话框的收益。
- **VM 退役候选**：暂不处理。`vm-test-*` 继续保持现状，不自动归档，也不把“尚未验收”误写成“已支持”。恢复或退役前仍须完成制品来源、摘要、宿主能力和真实运行验收。
- **观测证据能力**：进入下一阶段设计，先补后端契约，再做前端页面。目标是让管理员知道“哪个任务、哪个环境、哪个 generation、哪个时间范围、哪种证据状态”，并明确区分已验证覆盖、已知丢失、尚未封存和无法确认。

### 观测证据能力的拆分

1. **证据模型和状态定义（后端契约）**

   为每个 `campaign / match / assignment / generation` 定义只读证据摘要：manifest 前缀、已封存 segment 数量和字节范围、压缩状态、最后成功提交时间、source health、已知 loss counters、校验失败和当前维护任务。状态至少区分 `covered`、`partial`、`loss-known`、`pending-seal`、`verification-failed`、`unknown`；空事件不能直接映射为 `covered`。

2. **维护任务详情接口**

   在现有 observation health 之外提供管理员接口，按任务返回 `task_id`、类型、segment / generation、租约状态、开始 / 更新时间、失败类别、重试次数和安全的下一步提示。接口不得返回路径、凭据、原始事件或未验证的“完整”结论。

3. **按环境 / generation 查询接口**

   提供基于当前管理员权限的分页查询，筛选 `campaign_id`、Match、Assignment、generation 和时间范围；每条摘要绑定 committed manifest prefix、segment 范围和证据状态。接口不能把调用者提供的文件路径当作游标，也不能用 Loki 是否存在替代 canonical archive 状态。

4. **管理页展示**

   在平台健康页保留总览，在比赛 / Match / Assignment 详情页增加证据覆盖卡片、已知损失区间、失败任务链接和刷新时间。加载、空结果、已知丢失、校验失败与权限错误分开显示；没有后端状态时不显示“完整”或“无事件”。

5. **验证和上线门槛**

   先用 disposable PostgreSQL 和固定 fake source 覆盖状态转换、权限、分页、manifest continuation、segment seal / compression failure 和 loss evidence，再在独立主机验证真实 Tetragon source、重启、压缩和恢复。远端保全仍只实现接口，不把远端对象存在当作本地证据覆盖。

本阶段不先增加前端字段或用现有总览字段拼出 per-environment 结论；需要先冻结后端状态和证据语义，再实现消费者。

## 最终集成验收（2026-10-17）

验收对象：基于 `5c455bc97ba9f1ea5ec77f2441bd02902dd5daf8` 的累计未提交工作树，包含所有已实施批次及新增未跟踪文件。此节为当前验收结果；前文逐批记录是历史过程，不代替本节最终结果。未创建提交、PR 或执行合并。

### 整体 review 与本轮修复

独立复核累计变更的交叉影响，覆盖赛题归档、CLI 预检、HTTP 路径 / Unicode 校验、完整 revision 列表及消费者、管理员确认、动态赛题影响预览和观测刷新。

发现并修复一个 P2：`vm-test-L3-five-tier` / `vm-test-L3-tree-alpha` 的 Docker 路由器在 HCL 中独立声明 OCI `sha256`，原预检清单遗漏该约束，错误缓存镜像可能先通过预检再在 Apply 失败。根据相邻 Sysbox `pkg/provider/docker/image.go` 的实现，独立 `sha256` 应匹配 Docker image ID，而 source 中的 `@sha256:` 仍匹配 RepoDigest。现已分别保留并校验两个约束；新增错误 image ID 回归先失败后通过，并增加依赖清单不得漏掉 HCL OCI digest 的测试。复核修复后无剩余确认的 P1/P2 阻塞项。

两个 archive bundle 共 11 个文件与 HEAD 中原目录逐字节一致；16 个非归档 bundle 的全部 HCL 摘要与依赖清单一致。没有修改发布迁移或数据库 schema。

### 最终验证结果

| 检查 | 结果 | 边界 |
| --- | --- | --- |
| `make check` | 通过 | Go vet、前端 lint / format / TypeScript、146 个 Markdown 本地链接 |
| `GOFLAGS=-buildvcs=false make build` | 通过 | 完整前后端构建；环境 VCS stamping 限制仍在，未修改仓库默认配置 |
| `go test ./... -count=1` | 通过 | 全部 Go 包及架构 / API 契约；数据库验证另列 |
| `go test -race ./internal/core/scenario ./internal/app/publish ./internal/adapter/httpapi ./internal/app/coordination -count=1` | 通过 | 发布 / HTTP / 协调边界 race 检查 |
| `make test-db GOFLAGS=-race` | 通过 | 完整 repository suite 在新建一次性 PostgreSQL 上执行，非跳过的数据库验证 |
| `python3 -m pytest tests/python tests/e2e/unit -q` | **444 passed、3 skipped** | OCI 修复后完整重跑；显式 opt-in 的真实清理和需 root 的恢复用例未执行 |
| `npm --prefix web run test:browser -- --workers=2` | **239 passed（2.9 分钟）** | 完整生产 preview 浏览器套件，使用 mock API，不是真实 Sysbox |
| 归档字节 / HCL 清单核对、`git diff --check` | 通过 | archive 源内容保留，依赖摘要未漂移 |

静态检查与浏览器构建顺序执行，避免 Vite 临时文件干扰 lint。临时 PostgreSQL 项目 `cyberfield-test-1621353` 已自动清理，并只读确认无残留容器；没有操作现有比赛数据库、Sysbox、WireGuard 或生产观测游标。

### 收口结论与剩余边界

当前累计实现通过本地集成验收，可进入整理提交和 PR 阶段。未发现各批交叉引入的未修复阻塞项；这不表示所有运行环境风险已排除。

真实 Docker / Sysbox / WireGuard / Tetragon 验收仍需独立空闲主机与 verified SYSBOX_IMAGE。CLI 预检仍依赖操作者明确声明目标本地宿主，不覆盖远端 agent 或浏览器 / 直接 API 建赛。观测任务详情和按环境证据摘要仍为后续设计，当前未实现。邀请码倒计时 / 统一加入弹窗、VM 退役候选按用户决定暂缓。


## 追加安全修复：Grafana 退休环境授权（2026-10-18）

最终集成验收之后，用户要求深入核对管理员 / 蓝队日志访问，发现新的授权缺口：精确 Assignment API 已拒绝退休环境，Grafana 却仍按 Match 租户授权，未检查保留的退休成员；任意 LogQL 可查询同一租户的退休历史。这是先前验收未覆盖的边界，先前“无剩余确认阻塞项”不代表对此路径已有证明。

修复采用 fail-closed 的 Match 级策略：非管理员访问 Grafana 时，任一 Match 环境在成员列表或当前 Assignment 中标为退休即返回 403，不创建 Grafana organization，也不向上游代理请求。不能仅跳过退休行、隐藏入口或修改默认查询，因为数据源仍可读取整个 Match。管理员历史查询保留；蓝队仍可使用精确环境 API / 观测工作区访问未退休环境。重新导入产生新的 Assignment，但不会移除旧退休成员，因此不会解除整个租户的限制。

回归先确认旧实现允许退休后旧 cookie 请求到达上游，再覆盖初次授权、旧 cookie、GET 查询、POST datasource 查询、成员 / Assignment 状态差异、管理员历史访问和蓝队当前环境 read/export。此限制检查后续请求，不撤回已下载的数据，也不承诺中断退休事务提交前已获准的在途响应。

长期若要求蓝队继续使用混合历史 Match 的 Grafana，需要设计服务端可强制的细粒度日志授权或租户拆分；本次不改租户、不删除归档、不扩大蓝队权限。

验证结果：旧实现的两项退休授权用例先失败（蓝队请求实际到达假上游），修复后网关完整 `go test -race ./cmd/cyberfield-gateway -count=1` 通过；HTTP 与 authorization 包 race 测试通过。POST 回归补齐合法 Origin/CSRF，确保拒绝发生在退休授权层而不是认证层。独立安全 review 无确认阻塞项；146 个文档链接及 diff 检查通过。没有连接真实 Grafana/Loki、部署或合并。本次新增代码尚未包含在上一轮 239 项浏览器验收快照中；无前端改动，本轮针对网关回归。

## 历史日志浏览补充（2026-10-18）

用户明确优先需要管理员 / 蓝队方便查询重置前后的日志，而非先做证据覆盖模型。本轮实现：

- 蓝队历史代次默认从代次开始至结束，当前代次默认最近 24 小时；可选开始 / 结束时间和事件类型，查询采用固定时间快照，刷新只重读当前页。
- 使用现有签名游标分页，续传只提交 generation / event_type / cursor，不混入 start/end/limit。超过 24 小时的范围分段继续；事件身份和请求 key 绑定 Assignment、generation、范围、筛选与页位置，旧响应不覆盖新选择。
- 服务端按分钟扫描，前端每次有界跳过最多 60 个空页，检测重复游标；仍可直接修改时间范围。保留代次时间的亚毫秒精度，避免 Date.parse 截断结束边界导致尾部日志不可见。
- 管理员日志入口明确当前 Match 范围，增加整个比赛时间窗开关；不实现跨 Match 聚合，也不改变 Grafana 退休授权。在线 Loki 浏览与 canonical 归档导出分别说明。

历史起点回归先复现旧实现只查结束前一分钟，再修复。相关浏览器 14 passed，生产 preview 构建 / TypeScript、lint、format 通过。独立 review 指出的时间精度和长空区间操作问题已修复，复核无新增阻塞项。本轮只改前端及文档，不声称在线日志等于完整取证覆盖。

最终补充验证：纳秒起止边界与连续空分钟分页专项 1 passed；此前相关 14 项通过。146 个 Markdown 本地链接及 `git diff --check` 通过。首次相关浏览器启动曾超过 preview 的 120 秒等待期限，单独构建成功后重新启动套件通过；未放宽测试超时或修改运行实例。改动尚未提交或部署。

## 追加修复后的最终完整回归（2026-10-18）

用户要求在提交前重新完成完整集成验收，本轮对象包含 Grafana 退休环境授权修复、管理员整个比赛时间窗入口、蓝队历史日志时间范围 / 游标分页 / 空页扫描 / 纳秒边界，以及此前所有累计变更。基线仍为 `5c455bc97ba9f1ea5ec77f2441bd02902dd5daf8`；本轮只补验收记录，没有修改生产逻辑、放宽测试超时、提交或部署。

| 检查 | 结果 |
| --- | --- |
| `make check` | 通过：Go vet、前端 lint / format / TypeScript、146 个 Markdown 链接 |
| `go test ./... -count=1` | 通过 |
| `python3 -m pytest tests/python tests/e2e/unit -q` | **444 passed、3 skipped** |
| `make test-db GOFLAGS=-race` | 完整 repository suite 通过，真实一次性 PostgreSQL，153.5 秒 |
| `GOFLAGS=-buildvcs=false go build ./...` | 通过；沿用环境 VCS stamping 限制 |
| `npm --prefix web run test:browser -- --workers=2` | **242 passed（1.7 分钟）**；启动时完成生产前端构建 |
| 网关、HTTP、authorization、coordination race 套件 | 无其他重型测试并行时完整重跑通过，见下述首次失败记录 |
| archive 内容、HCL 清单、diff 检查 | 11 个归档文件与基线字节一致，16 个依赖清单摘要一致，`git diff --check` 通过 |

### 首次 race 失败及复现记录

首次同时运行多个重型检查时，`TestThreeThousandSameTimestampRecordsPageWithoutLoss` 返回 502（`observation group unavailable or malformed`），用例耗时约 139 秒。该路径有固定 15 秒查询 / HTTP deadline；压力用例会多次读取约 6 MiB 的同时间戳事件组。未修改对应生产实现、测试阈值或断言。

其他套件结束后，原用例独立 `-race -count=1` 运行通过（11.56 秒）；随后完整网关、HTTP、authorization、coordination race 套件在无其他重型检查并行时重跑通过。现象与并行资源压力相关，尚未证明首次错误的唯一底层原因；保留该次失败作为资源敏感测试记录，CI 中避免与数据库 race / 多个构建任务竞争同一受限 runner。

本轮临时项目 `cyberfield-test-2843609` 已自动清理，只读确认无残留容器。没有访问现有比赛数据库、真实 Grafana/Loki 或 Sysbox/WireGuard/Tetragon 运行实例。

结论：追加修复后的最终代码已通过完整本地集成回归，可整理提交 / PR；此前 239 项浏览器结果由本轮 242 项结果更新。真实运行时验收仍待独立空闲宿主与 verified SYSBOX_IMAGE；Python 的 3 个跳过项不作为通过证据，远端/API 制品预检与证据覆盖设计的范围限制不变。
