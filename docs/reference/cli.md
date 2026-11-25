---
title: 命令行参考
description: `./sysfield` 的子命令清单；参数以 --help 为准。
---

# 命令行参考

`./sysfield` 是运维与联测的统一入口。本页只列子命令和一句话用途；参数、选项和默认值以 `./sysfield <命令> --help` 为准。`tests/python/test_cli_doc.py` 检查本页覆盖了每个子命令。

## 全部命令

| 命令 | 作用 |
| --- | --- |
| `./sysfield up` | 首次启动全栈（包含依赖）；`--offline` 只用本机已有镜像，不构建不拉取 |
| `./sysfield deploy` | 构建并更新应用（不重启数据库或 WireGuard） |
| `./sysfield down` | 停止服务，保留数据卷 |
| `./sysfield status` | 查看容器状态 |
| `./sysfield logs` | 跟踪应用日志 |
| `./sysfield restart` | 重启进程；更新代码或配置请用 deploy |
| `./sysfield health` | 检查网页入口、会话接口与 readiness |
| `./sysfield config-check` | 校验 Compose 配置，不输出密钥 |
| `./sysfield backup-db` | 备份平台 PostgreSQL（不包含外部服务或环境资源） |
| `./sysfield scenario` | 导入赛题、列出模板或运行单题联测 |
| `./sysfield campaign` | 多队多题比赛脚本 |
| `./sysfield sysbox` | Sysbox 宿主身份初始化与首次启动 |
| `./sysfield migrate-config` | 离线转换旧配置并保留实例/卷身份，不执行部署 |
| `./sysfield state` | 运行状态预检、离线复制和备份校验 |
| `./sysfield upgrade-precheck` | 只读升级兼容预检；不写数据库、不改变运行资源 |
| `./sysfield auth` | 创建受限 API service credential |
| `./sysfield compose` | 用本实例的项目名与环境文件执行 docker compose（参数写在 -- 之后） |
| `./sysfield init` | 生成控制面 .env：随机密钥、数据目录、公开地址与镜像；不启动任何东西 |
| `./sysfield doctor` | 只读体检：配置、密钥强度、磁盘、worker 可达性、检测服务和容器状态 |
| `./sysfield reset` | 归档本实例比赛并等待资源释放；保留成绩和记录 |

## worker

在 worker 主机上运行 `init`、`up`；在控制面上运行其余命令。流程见[分布式部署](../get-started/distributed.md)，语义见 [worker 管理](../guides/workers.md)。

| 命令 | 作用 |
| --- | --- |
| `./sysfield worker bundle` | 在控制面上打包 worker 需要的文件与 release.json，复制到 worker 即可 |
| `./sysfield worker preflight` | 在 worker 主机上只读体检：Docker、Compose、时间同步、镜像、与 release.json 是否一致 |
| `./sysfield worker init` | 在 worker 主机上生成秘密、worker.env 和 join 文件 |
| `./sysfield worker up` | 在 worker 主机上一步启动：检查、准备、启动 Sysbox、注册身份、启动其余服务 |
| `./sysfield worker add` | 登记一台 worker（读 join 文件，先探测可达性） |
| `./sysfield worker list` | 列出已登记的 worker |
| `./sysfield worker cordon` | 不再向该 worker 放新环境 |
| `./sysfield worker uncordon` | 恢复放置 |
| `./sysfield worker retire` | 永久退役一台已 cordon 且已清空的 worker（仅数据库模式） |
| `./sysfield worker capacity` | 设置该 worker 的环境数上限，0 表示只由 worker 自己准入 |
| `./sysfield worker adopt` | 把 .env 里手写的四个 worker 变量收进 workers.json |
| `./sysfield worker import` | 把四个 worker 变量导入数据库（此后数据库是唯一来源，改动对运行中的服务生效） |

## detector

每场比赛一套检测与评分服务，见[检测与评分](../guides/detector-and-scorer.md)。

| 命令 | 作用 |
| --- | --- |
| `./sysfield detector up` | 签发凭据并以预览模式启动 |
| `./sysfield detector publish` | 确认后切到发布模式 |
| `./sysfield detector down` | 停止这一套服务 |
| `./sysfield detector status` | 查看容器和评分报告 |
