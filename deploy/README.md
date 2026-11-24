# 部署资源

实例准备、配置、启动和域名入口统一见[部署指南](../docs/guides/deploy.md)；备份、升级与恢复见[运维指南](../docs/guides/run-a-competition.md)。命令从仓库根执行。

| 目录 | 用途 |
| --- | --- |
| `compose.yaml`、`config/`、`images/`、`nginx/` | 平台唯一基础 Compose 入口、配置、镜像与代理 |
| `detector/` | 每场比赛一套的检测服务与评分服务（独立 Compose 项目），见[检测 Docker 部署](detector/README.md) |
| `worker/` | 远端 worker 宿主栈，由 `SYSFIELD_NODE_ROLE=worker` 选用，见[多宿主运行](../docs/concepts/workers-and-placement.md) |
| `optional/vm/` | 显式启用的 VM overlay 与后端准备 |
| `infrastructure/panabit/` | 独立流量审计基础设施 |
| `tools/dsh/` | 外围工具容器，不属于控制面 |
| `test/soak/` | 隔离测试镜像 |

运行数据、虚机磁盘、安装介质和授权文件放在仓库外；其他目录不会由基础 Compose 自动启用。
