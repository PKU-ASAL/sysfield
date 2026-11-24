# 2026-11-23 Office blog 的 Apache 启动竞态

- 状态：修复待合并；验收结果随 PR 提供，不以历史启动记录代替当前完整验收
- 影响：Office 赛题冷启动验证；blog 提前退出，拓扑不能正常就绪
- 首次发现：2026-11-23（北京时间；具体时刻未记录）
- 组件：赛题 Docker 初始化脚本；不是 Sysbox 或 sysfield 核心变更
- 回归入口：`tests/python/test_office_v2_contract.py`、`make e2e-office-intranet-v2`

## 期望行为

镜像的前台 Apache 必须是容器 PID 1；provisioner 只等待并重载该主进程，
绝不能启动另一个后台 Apache。超时或信号持续失败必须令初始化失败。

## 时间线与症状

- 2026-11-23：真实冷启动发现 blog 的镜像前台 Apache 报 `already running` 后退出；
  初始化脚本的重载命令却可能已经返回成功。修改等待与信号逻辑后，新的不可变 revision
  的 19 个节点启动成功。这是启动验证，不是七 flag、观测、清理全链验收。
- 2026-11-23：同步 `dev` 后发现上游已增加 PID 文件必须为 `1` 的门槛，但重载仍调用
  `apache2 -k graceful`。本分支保留上游门槛与超时，只把重载替换为 `kill -USR1 1`。
  扩展回归在替换前出现 4 个预期失败，替换后 14 个用例通过。

## 根因与恢复边界

直接故障是镜像 ENTRYPOINT/CMD 与 provisioner 并发：`apache2 -k graceful`
在服务尚未运行时可以启动后台 daemon；随后镜像前台进程与其冲突并退出。
PID 文件检查降低竞态机会，却不能把一个具有启动能力的命令变成纯信号操作。

这是赛题服务生命周期错误，不是健康检查应当放宽的情况；配置检查或 provisioner
返回成功都不能证明容器主进程仍在运行。历史失败环境的清理曾返回
`observation_unknown`；本修复不修改 Sysbox 的停止证明或清理规则，不把 unknown
改成成功，也不通过重启策略隐藏退出。恢复须遵守 [边界](../../concepts/boundaries.md)
和 [运维](../../guides/run-a-competition.md) 的权威释放证据要求。

## 修复与证据

`campaigns/scenarios/prod/L5-office-intranet/sysbox/files/blog/flaglization.sh`
保留 `apache2 -t`、最多 180 轮等待 PID 1、最多 60 轮重载重试与失败退出；
重载只发 `USR1`，不再调用可创建 daemon 的命令。

确定性回归用 shell 函数替换 `kill` builtin，绝不向测试宿主的真实 PID 1 发信号：

```sh
python3 -m pytest tests/python/test_office_v2_contract.py -q
```

覆盖延迟 PID 1、错误/非法/缺失 PID、旧 PID 转为主进程、信号暂时失败、
信号耗尽以及无效配置。断言观察到的是信号调用，而不是另起 Apache。

真实回归使用现有 `e2e-office-intranet-v2` 套件，先检查全部 19 个节点及 blog
PID 1，再通过 WireGuard 完成七个 flag 共 2100 分和蜜罐假 flag 拒绝。
受控无秘密标记必须出现在规范归档中；显式归档比赛、等待权威清理、确认无残留后，
仍须能通过鉴权 export 读到该标记。运行前提和证据文件见
[E2E 地图](../../../tests/e2e/README.md#赛题与解题)。

## 兼容与残余风险

- 不改变 HCL、镜像内容、漏洞、flag、平台 API 或数据库；不要求重建或推送赛题镜像。
- bundle 内容改变，必须重新导入并绑定新 revision；旧 revision 与已运行环境不自动更新。
- PID 1 是该镜像的明确契约，不应把此脚本直接复制给其他进程模型。
- 本分支不修复异常退出后 Sysbox 的历史清理边界；失败或缺失证据仍然必须报告。

## 相关

- [赛题启动契约](../../guides/scenarios.md#docker-主进程与初始化并发)
- [启动竞态教训](../../agents/lessons.md#scenario-process-startup)
- [行为变化](../changelog.md)
