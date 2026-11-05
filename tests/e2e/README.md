# E2E 测试

本目录区分无需数据面的 `unit/` 与真实宿主验收。单元/浏览器预览通过不证明真实 Sysbox、WireGuard 或观测源已验收；历史结果按基线保存在[归档](../../docs/archive/README.md)。

部署复用 `deploy/compose.yaml`，测试 overlay 为 `tests/e2e/compose.override.yaml`，配置为 `tests/e2e/env/e2e.env`。需要支持 `!override` 的 Compose。测试只使用明确归属的隔离实例，不能继承生产状态或与另一组数据面并行运行。

全流程端到端测试：部署隔离平台 → OAuth 管理员登录 → 发布赛题 → 建赛/组队 →
开赛 → 选手接入 → 解题提交 → 计分/排行榜 → 归档 → 清理校验。

`e2e-offensive-full` 验证 shared Match 的红队攻击记分、蓝队 G0/G1 观测与导出、自助 reset、归档清理。`e2e-adversarial` 验证必需红蓝席位与只读蓝权限。`e2e-flow` 验证 offensive 的每队独立多赛题切换；`e2e-access` 另含三条接入侧验收：

- 数据面重启：只重启 `access` 服务，已签发的接入必须以同一份 wg0.conf 恢复（环境不重建，
  flag 不变），已撤销的租约则不得恢复。
- 隔离：先把 A 的配置按选手改配置的方式放宽（同时改 `AllowedIPs` 与配套 `ip rule` 行），
  声明 B 队网段和数据面自身地址 `100.64.0.1/32`；A 仍只能到达自己的环境。B 必须能到达
  自己的环境，否则该断言会因为目标从未起来而假通过。
- 跨队 API 权限：A 的浏览器 session 打 B 的 assignment（activate/provision/progress/submit）
  必须全部 403，且不得给 B 计分；同一批调用打在 A 自己的 assignment 上必须不被 403，
  否则「全是 403」也能骗过断言。这条不需要环境，因此不激活任何 assignment。

比赛套件共享 `CompetitionFlow`（admin 生命周期）与 `ContestantDriver` 接口；观测套件复用建赛/收敛流程，在赛题节点执行受控事件探针：

| 套件 | driver | 触发 | 依赖 |
|------|--------|------|------|
| `e2e-flow` | `ReferenceContestant`（固定攻击步骤） | 隔离完整栈 | Docker + Sysbox + WireGuard，无模型密钥 |
| `e2e-closed-loop` | 真实 CLI 导入 + `ReferenceContestant` + 蓝队观察席 | 隔离完整栈（含观测层） | Docker + Sysbox + WireGuard + Tetragon；`SYSBOX_IMAGE` + `E2E_OBSERVATION_STORAGE_ROOT` |
| `e2e-boundaries` | 可见性/窗口/失败所有权探针 | 隔离栈 | Docker + Sysbox + WireGuard；`SYSBOX_IMAGE` |
| `e2e-access` | `ReferenceContestant`（固定攻击步骤） | 隔离完整栈 | 同上；重启数据面、跨队隔离、放宽配置 |
| `e2e-offensive-full` | 真实攻击与观测 | 独立红蓝共享 Match | Sysbox + WireGuard + Tetragon；G0/G1 导出、reset 与清理 |
| `e2e-adversarial` | 红蓝权限探针 | 红蓝共享 Match | 必需蓝席、红队观测拒绝、蓝队 flag 拒绝 |
| `e2e-resource-execution` | 受控慢 Apply | controller 和 Sysbox API 重启 | 至少 2 个 worker；原 receipt 恢复 |
| `e2e-live` | `ReferenceContestant`（固定攻击步骤） | 指定平台 | `E2E_BASE_URL` + 预创建的 `E2E_TOKEN_FILE` |
| `e2e-dsh` | `DshContestant`（`dsh --profile headless`） | 显式选择 | 额外需要模型网关密钥 |
| `e2e-observability` | 真实事件探针，无模型 | 隔离完整栈 + 观测层 | 额外需要内核 BTF/eBPF 与特权采集能力 |
| `e2e-recovery` | 真实备份、双库恢复、确定性解题 | 顺序建立源/目标隔离栈 | 同观测层；需要恢复文件属主的 root 权限 |
| `e2e-vm` | Firecracker L1 专项验收 | 显式 VM overlay | `/dev/kvm`、审计过的 Firecracker、VM rootfs 和独立 Sysbox agent |

## 运行

以下套件需要 root、空闲 `cfwg0`、显式已验证 `SYSBOX_IMAGE`，并且必须在同一宿主串行运行。观测套件还需 `E2E_OBSERVATION_SOURCE_IMAGE` 指向已构建的 sensor 镜像；`e2e-closed-loop`、`e2e-offensive-full` 等 `observe` profile 套件另需 `E2E_OBSERVATION_STORAGE_ROOT` 指向专用磁盘目录。`PYTHON` 可指向已安装 pytest 的解释器。

```sh
make test SUITE=e2e-flow    # 核心主链路全流程
make test SUITE=e2e-closed-loop # 单套件闭环：CLI 导入→三题切换→解题→蓝队观测/导出→归档清理
make test SUITE=e2e-boundaries  # entry-only/admin-only、窗口拒绝、失败 Apply 保留所有权
make test SUITE=e2e-access  # 接入隔离与恢复
make test SUITE=e2e-observability # Tetragon/文件/Loki/鉴权/进程指标与恢复
make test SUITE=e2e-recovery # 离线备份→新项目恢复→历史查询→新比赛
make test SUITE=e2e-offensive-full # offensive shared Match 全流程
make test SUITE=e2e-adversarial # adversarial 席位权限
make test SUITE=e2e-resource-execution E2E_RESOURCE_WORKERS=2
make test SUITE=e2e-live      # 指定平台全流程
make test SUITE=e2e-dsh       # headless dsh 全流程，需模型密钥
make e2e-clean        # 清理残留 E2E Compose 栈

# 一键入口（dsh 自动构建；live 只接受预创建 token 文件）
make e2e-dsh
make e2e-live-preflight
make e2e-live
make e2e-vm-preflight   # 仅检查显式 VM 环境；不会启动 Firecracker
make e2e-vm ARGS="--attempt 1"
```

`make test SUITE=e2e-dsh` 只读取当前进程环境中的模型密钥；独立 dsh-web 使用的 `.env.dsh` 不会被自动加载。

或直接：

```sh
uv run --with pytest --with pyyaml python -m pytest tests/e2e/test_flow.py -v
uv run --with pytest --with pyyaml python -m pytest tests/e2e/test_access.py -v
uv run --with pytest --with pyyaml python -m pytest tests/e2e/test_dsh.py -v
```

单测（无需 Docker/Sysbox）：

```sh
uv run --with pytest --with pyyaml python -m pytest tests/e2e/unit -q
```

## 约束

- 唯一 mock 是 UAAA 上游；sysfield-match、PostgreSQL、Sysbox、Docker topology、
  WireGuard、赛题、team token、接入包、Agent token、提交、计分、排行榜、归档
  清理全部用真实实现。
- 每次运行使用唯一 Compose project、动态端口、tmpfs 数据与唯一 campaign ID。
- 每个隔离栈自动生成独立的 WireGuard 控制凭据，仅交给 `api` 和 `access` 服务。
- 成功默认清理；失败保留脱敏日志（team token、API token、WireGuard 私钥、flag
  原文不出现在日志或报告里）。
- `e2e-dsh` 最多两次独立 Agent 尝试，每次新 workspace；不得回退到 reference
  solver。
- 运行需要宿主具备 wg-quick、ip、/dev/net/tun、root 与网络管理能力；套件自行启动数据面。已有 `cfwg0` 时 `Stack.start()` 会
  拒绝启动，避免与开发平台冲突。
- 调试数据面失败时可设置 `E2E_KEEP_STACK=1` 保留失败栈、比赛和 topology；默认测试结束自动归档并删除容器、网络和临时卷。调试完成后必须手动归档/销毁。
- 若需要验证本地 Sysbox 修复，可先构建 `sysbox:sysfield-current`，再通过 `SYSBOX_IMAGE=sysbox:sysfield-current` 传给 E2E；不要把本地镜像名写入默认 Compose 配置。

## 安全清理范围

e2e-clean 只删除严格匹配生成格式的 E2E Compose 项目标签资源，清单读取失败时不开始删除；正常停止容器后再删除，允许 WireGuard 清理防火墙规则。没有该标签的 Sysbox 动态容器、网络和共享 dsh 网络会保留。

需要时先按已知的精确 topology 做归档/销毁，再清理 Compose 栈；不得按全局 cf- 前缀批量删除。命令成功只代表其项目标签资源清理完成，不代表未标记的动态环境全部释放。

## 目录

```
tests/e2e/
  compose.override.yaml 测试差异和 mock-uaaa（复用平台基础定义）
  env/e2e.env           测试静态参数
  fixtures/campaign.yaml 比赛 fixture
  fixtures/campaign-closed-loop.yaml 闭环 fixture（三题切换 + 蓝队观察席）
  harness/              编排与断言（api/auth/campaign/package/cleanup/report/stack）
  harness/scenario_cli.py 真实 `./sysfield scenario import` 凭据与会话文件
  harness/contestants/  ContestantDriver 实现（reference、dsh）
  services/mock-uaaa/   Mock UAAA（authorize/token/userinfo/jwks）
  unit/                 纯逻辑单测（fake transport，无需容器）
  test_flow.py          e2e-flow 核心主链路
  test_closed_loop.py   e2e-closed-loop 单套件闭环（导入/切换/观测/导出/清理）
  test_boundaries.py    e2e-boundaries 可见性、窗口与失败 Apply 所有权
  test_access.py        e2e-access 接入隔离与恢复
  test_live.py          e2e-live 全流程
  test_dsh.py           e2e-dsh 全流程
  test_observability.py Tetragon 观测专项（12 个用例，含持久补发与引用登记）
  test_recovery.py      双库、原文、身份与恢复后业务操作验收
```

## 真 UI 冒烟（设计，未实现、未在真实栈上运行）

这一层不属于上面的 pytest 套件，也**不是**把 `apps/match/tests` 的 mock 页面搬到真实后端。
目标是用真实浏览器打真实 web 端口，只保留 3–5 条关键路径：

1. 管理员经 mock UAAA 登录（`/auth/oauth/login` 的 PKCE 回跳链）。
2. 管理员建赛并选择已导入赛题。
3. 红队用队伍 token 登录并提交 flag。
4. 蓝队观察席查看观测并在 UI 触发导出。
5. 管理员归档并看到清理完成。

建议实现方式（未验证）：

- 新配置 `tests/e2e/ui/playwright.real.config.ts`，`baseURL` 只从
  `E2E_UI_BASE_URL` 读取，`webServer.reuseExistingServer: false`，禁止
  mock `page.route`，不依赖 `apps/match/tests/fixtures.ts`。
- 由 `scripts/e2e_ui_smoke.py`（或新的 make 目标 `e2e-ui-smoke`）在 Python 侧
  `Stack.create/start`，把 web 端口、管理员 cookie/队伍 token 通过临时文件和
  环境变量交给 Playwright，`finally` 中归档并 `Stack.stop`；浏览器进程不得继承
  `SYSBOX_IMAGE` 之外的生产凭据。
- 登录复用 `tests/e2e/harness/auth.py` 已证明可行的 OAuth + cookie 链；红队席位
  需要确认 UI 是否提供 team token 入口，否则用 `/auth/team/join` 建立会话后再导航。

未决问题：

- UI 是否暴露赛题导入；若没有，导入仍走 CLI，UI 用例只从“已导入的 revision”开始。
- 蓝队导出在 UI 上是否已有入口；若只有 API，则该路径会退化为设置 cookie 后调用 API，
  不再是纯 UI 冒烟。
- 真实栈启动 2–4 分钟、每条路径 10–30 秒；是否值得进 PR 阻断需要单独的 runner 预算。
- Playwright 与 pytest 的栈生命周期归属：两个进程都要 root/Docker，必须串行且不能
  和上述套件共用宿主。
