# Unified E2E Suite Runner Design

状态：已批准。日期：2026-09-22。

## 目标

CyberField 通过统一命令 `make test SUITE=<suite>` 选择测试能力。测试套件只描述测试范围，不包含 PR、staging、nightly、release 或其他 CI/CD 环境语义。

## 测试套件

- 未指定 `SUITE`：运行现有本地默认测试，不连接外部平台。
- `unit`：运行 Go 单元测试。
- `db`：启动一次性 PostgreSQL 并运行存储集成测试。
- `module`：运行 Python 模块测试。
- `browser`：运行浏览器测试。
- `e2e-allinone`：启动隔离的完整 CyberField 栈，通过 Mock UAAA 建立真实管理员会话并执行完整比赛流程。
- `e2e-live`：连接调用者通过 `E2E_BASE_URL` 指定的已部署 CyberField，使用 `E2E_TOKEN_FILE` 中的受限 Service Account 凭据执行相同比赛流程。
- `e2e-dsh`：保留真实 headless dsh contestant 测试，作为显式选择的独立套件。
- `all`：运行所有不要求外部平台地址或模型密钥的本地套件；不隐式运行 `e2e-live` 或 `e2e-dsh`。

未知 `SUITE` 必须快速失败并列出合法值。套件不得通过 CI 环境变量猜测要运行的目标。

## 共享比赛流程

`e2e-allinone` 和 `e2e-live` 共用一个 `CompetitionFlow`：

1. 发布测试场景；
2. 创建具有唯一 `e2e-` 前缀 ID 的比赛；
3. 添加两支测试队伍；
4. 断言 committed 阶段没有运行 topology；
5. 开赛并等待全部 assignment ready；
6. Team A 通过 team session、接入包和 assignment-scoped Agent token 提交真实正确 flag；
7. Team B 提交错误 flag；
8. 验证得分、排行榜和积分历史；
9. 归档比赛并等待资源清理完成。

选手路径始终使用真实 team token、team session、接入包、WireGuard、Agent token 和 flag 提交接口。测试不得直接写数据库制造业务状态。

## 管理认证

`e2e-allinone` 沿用现有 Mock UAAA OAuth 登录，验证平台完整认证边界。

`e2e-live` 使用 opaque Bearer Service Account token。第一版提供专用的 `e2e-runner` 服务权限，允许：

- 发布测试场景；
- 创建、读取、开赛和归档 `e2e-*` 命名空间内的测试比赛；
- 管理这些比赛的测试队伍；
- 读取这些比赛的 assignment、排行榜和清理状态。

它不能操作非 `e2e-*` 比赛，不能管理用户、管理员或认证配置，不能读取其他比赛秘密，也不能执行全局 reset。凭据只从 `E2E_TOKEN_FILE` 读取，不通过命令行参数、日志或 artifact 输出。

## Live 配置

`e2e-live` 只接受显式输入：

```sh
make test SUITE=e2e-live \
  E2E_BASE_URL=https://cyberfield.example \
  E2E_TOKEN_FILE=/run/secrets/cyberfield-e2e-token
```

缺少参数、token 文件不可读、token 为空或 URL 非 HTTP(S) 时必须在创建比赛前失败。测试不修改目标平台的认证模式，不启动 Mock UAAA，也不访问目标平台数据库。

## 清理和诊断

每次运行使用随机 `e2e-<run-id>` campaign ID。正常和失败退出都尽力归档本次测试创建的比赛，但不得删除历史成绩或直接删除数据库记录。

`e2e-allinone` 可以使用其自有临时栈执行 PostgreSQL、Docker、WireGuard 和 subnet 残留断言。`e2e-live` 只通过公开管理 API 等待 `cleanup_state=complete`，不要求目标主机或数据库访问权限。

日志和 artifact 不得包含 Service Account token、team token、Agent token、WireGuard 私钥或 flag 原文。

## 非目标

- 不在测试代码中定义 CI/CD job 或触发条件。
- 不自动识别 staging、production 或其他部署环境。
- 不让 `e2e-live` 临时切换平台到 Mock UAAA。
- 不使用导出的浏览器 cookie、数据库插入或免认证开关。
- 不在第一版引入外部策略引擎或通用工作负载身份系统。
