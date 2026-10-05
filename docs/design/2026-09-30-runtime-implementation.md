# 部署与运行状态实施记录

2026-10-02 补充：持久观测补发、observations 引用登记和完整离线恢复演练已完成，见 [最新验收](../operations/2026-10-02-replay-recovery-acceptance.md)。以下保留 9 月 30 日原始批次记录。

日期：2026-09-30。代码基线：e8da170。此记录区分代码完成、自动化验证和需要专用环境的验收；不将历史 E2E 结果作为本次部署变更的实机证明。

## 已落地

| 批次 | 代码结果 | 验证边界 |
|---|---|---|
| B0 | Go 镜像明确复制源码；排除本地环境文件/备份；声明 Docker socket 能力；新增部署导航 | 真 BuildKit 使用临时假秘密验证 .env/.env.dsh 排除；没有读取真实秘密 |
| B1 | 统一实例与绝对路径；CLI/Make 共用 Compose argv；比赛脚本传递实例路径；reset/clean 复用认证归档流程 | 路径、profile、清理范围、错误保留等单测；不执行全局前缀删除或 TRUNCATE |
| B2 | E2E 使用平台基础 Compose + 36 行 overlay；生产参数不继承；数据库为测试 tmpfs；DSH 网络验证 owner | 真 Compose 解析验证端口/挂载；一次性 PostgreSQL 集成通过；完整比赛 E2E 已实机通过 4 项（见后续验收补充） |
| B3 | images/config/scripts 归位，旧分片与独立 E2E 服务清单移除，前端 Dockerfile 保留在 web | 配置解析、源码引用、Go/前端构建验证；本机旧数据目录未移动或删除 |
| B4 | 新增 state preflight/copy/backup/verify；保留源、权限和身份；校验实际挂载及本地数据库归属 | 临时文件故障与校验测试通过；未复制用户数据，未执行真实完整备份/恢复演练 |
| B5 | 分离 /health 与 /ready；web 健康检查使用 /ready；原始观测分卷、句柄上限；取流错误可见；日志和指标容量配置 | Go 回归与前端构建/浏览器用例通过；真实 Tetragon→文件/Loki→gateway 专项后续已完成 9 项实机验收 |
| B6 | CLI 模板与导入输出标注两个 L3 场景依赖外部镜像、交付未验收 | 没有捏造镜像来源，也未宣称关闭 F06b |

## 复核后补充的边界

- 显式空 profiles 也覆盖 COMPOSE_PROFILES，防止进程环境偷偷启用数据面。
- 不把目录存在或一份过时标记当作完整迁移。数据面关闭时，Sysbox API 的状态迁移检查仍执行；up/start/restart/run 都经过启动保护。
- reset 要求超级管理员，并同时核对 project 与所选控制面容器运行标识；跨主机同名 project、局部 E2E token 列表不能冒充目标实例。
- 配置路径按明确基准解析，保留路径内 #，拒绝旧相对路径歧义；默认路径也解析符号链接。
- 维护检查包含 restarting/paused 等状态；复制和备份的 Sysbox home 必须与实际挂载相符，缺少身份或本地数据库关联就失败。
- 外部/共享数据库不由本地恢复包工具代管。配置与实际 PostgreSQL 不匹配时，创建备份前即拒绝。
- E2E 只有已确认归属的 DSH 网络才能复用或删除，启动前失败不移除已有共享网络。

## 操作语义调整

原 reset/campaign clean/scenario clean 的直接删除路径不能证明安全归属，现统一改为归档并等待后台回收。成绩、历史和身份保留；不是全库归零，也不释放原比赛 ID 供复用。真正的灾难恢复/重建按独立维护流程处理。

原始观测按 64 MiB 分卷并保留旧段，最多 64 个文件句柄；这是文件大小和句柄管理，不是总归档容量上限。容器日志 10 MiB × 3，Prometheus 15 天/5 GB。Loki 失败补发、历史观测入库、原始证据过期删除策略没有混入此次改造。

## 验证记录

- Go 全量测试与 go vet 通过。首次受 sandbox socket 限制的运行不算通过，放开本地测试服务器权限后复跑通过。
- 前端生产构建通过；浏览器 68 项通过，仍有少数 fixture 未覆盖请求的本地 API connection-refused 日志，不作为实机浏览器链路证据。
- 一次性 PostgreSQL：make test-db PROJECT=cyberfield-layout-review 通过，独立项目退出后复查无容器、网络或卷残留。
- Python 模块与 harness 测试：176 通过、2 跳过；真实破坏性 cleanup 用例仍为显式 opt-in，未用默认跳过掩盖实机验证。
- 真 BuildKit scratch 构建：只使用 /tmp 假配置，公共 fixture 保留，.env 与 .env.dsh 不进入导出上下文。
- 配置解析、文档链接与 git diff --check 通过。

## 实机验收补充

2026-09-30，基于 7620c6e 的共享部署栈完整比赛 E2E：4 passed in 270.71s。管理网段真实报文、跨队访问、数据面重启恢复与归档清理均通过，测试项目及隧道零残留。运行条件和历史网络残留边界见 [完整流程验收](../operations/2026-09-30-fullflow-acceptance.md)。

## 下一阶段的实机门槛

1. 已完成共享部署版本的 4 项比赛 E2E；后续部署或数据面修改后复验。
2. 已完成观测层 9 项实机验收，含采集、查询、越权拒绝和依赖失败恢复；详见 [观测验收](../operations/2026-09-30-observability-acceptance.md)。
3. 维护窗口中按运行清单迁移真实 home/日志/必要制品，执行独立恢复演练；不能用本次 fixture 测试宣称完成。
4. 获取并验收 F06b 对应镜像。
5. 任意端口/网段组合、多宿主共享 Sysbox、多数据面并行和多控制面副本仍不在本轮支持保证内。
