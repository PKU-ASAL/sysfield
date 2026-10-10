# 全流程 E2E 设计

状态：已批准，待实施。更新：2026-09-19。

## 目标

建立两条共享同一比赛流程的端到端测试：

- `e2e-allinone` 使用确定性的 reference contestant，运行隔离完整栈。
- `e2e-live` 使用调用者预先创建的受限 Service Account token 连接指定平台，运行同一流程；不接受管理员 cookie，也不自动签发凭据。
- `e2e-dsh` 使用真实 `dsh --profile headless` 和模型网关，作为显式选择的额外 contestant 测试。

两条流程都必须发布真实赛题、创建比赛和队伍、验证未开赛不分配资源、开赛并等待环境就绪、以队伍身份获取题目和接入包、经 WireGuard 访问题目、提交 flag、验证最终排名、归档比赛，并验证资源清理完成。`e2e-allinone` 使用 OAuth 管理员登录和隔离栈；`e2e-live` 使用调用者预先创建的 Service Account token 和指定平台。

## 目录边界

`deploy/dsh/` 只管理 dsh 运行镜像及 web/headless 两种入口。公共依赖、版本和 CyberField skill 只维护一份。

`tests/e2e/` 管理测试编排、Mock UAAA、fixture、contestant driver 和断言。测试不得导入会以 `SystemExit` 退出或直接删除生产数据的 `scripts/campaign.py`。

运行 artifact 写入 `.cyberfield/e2e/<run-id>/`，不进入源码目录。成功默认清理，失败保留脱敏日志；任何退出路径都必须停止 Compose project。

## 认证与真实性

`e2e-allinone` 唯一 mock 是 UAAA 上游。Mock UAAA 提供 authorize、token、userinfo 和 JWKS，CyberField 仍执行真实 OAuth state、callback、session、角色和 CSRF 校验。`e2e-live` 不切换认证配置，直接使用受限 Service Account。

CyberField、PostgreSQL、Sysbox、Docker topology、WireGuard、赛题、team token、接入包、Agent token、提交、计分、排行榜和归档清理全部使用真实实现。`e2e-allinone` 和 `e2e-live` 的 reference contestant 是固定攻击步骤，不是 API mock。`e2e-dsh` 不允许回退到 reference contestant。

## 流程

1. 以唯一 Compose project、动态端口和 tmpfs 数据启动隔离栈。
2. 通过 Mock UAAA 登录测试超级管理员。
3. 发布 `test-L1-struts2-rce`，创建短窗口 committed 比赛。
4. 创建两支队伍，保存一次性 team token；断言 committed 阶段没有 Sysbox topology。
5. 开赛并等待 active assignment ready。
6. 使用第一支队伍 token 登录，读取 contestant 信息，显式 provision 后下载 package，并创建 assignment 范围 Agent token。
7. contestant driver 解压 package、建立 WireGuard、获取并提交 flag。
8. 断言第一支队伍得分且排名高于未解题队伍，并检查历史曲线。
9. 归档比赛，轮询 `cleanup_state=complete`。
10. 断言 Sysbox、Docker、WireGuard lease、package 和 subnet 无该 run 残留，最后销毁测试栈。

## 失败与安全

每个阶段有独立 deadline；报告记录阶段、耗时、错误和诊断路径。日志不得包含 team token、API token、WireGuard 私钥或 flag 原文。测试只连接自己启动的 PostgreSQL，内部清理断言只执行只读 SQL。

`e2e-dsh` 缺少模型配置时明确失败。允许最多两次独立 Agent 尝试，每次使用新 workspace 并单独保存日志；两次都失败才判失败，且不得执行 reference exploit。

## 运行

使用 `make test SUITE=e2e-allinone`、`make test SUITE=e2e-live` 或 `make test SUITE=e2e-dsh` 选择测试。三者使用同一个 `run_competition_flow(driver)`，仅认证方式和 contestant driver 不同。
