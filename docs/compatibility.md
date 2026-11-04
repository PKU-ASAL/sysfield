# 命名与兼容性

产品统一称为 **sysfield**，认证比赛子系统称为 **sysfield-match**。CyberField 是历史名称；现行用户说明使用新名称，历史资料及兼容接口保留旧拼写。

## 保留的技术标识

| 标识 | 为什么保留 |
| --- | --- |
| `./cyberfield`、`scripts/cyberfield.py` | 现有 CLI 入口；没有等价的 `./sysfield` 命令 |
| `CYBERFIELD_*`、`.cyberfield/` | 部署配置与实例数据约定，不随品牌修改迁移 |
| `github.com/pku-asal/cyberfield` | `services/match/go.mod` 的模块路径与已有导入 |
| `services/match/cmd/cyberfield*` | 已有二进制入口目录，与 Compose 服务职责名不同 |
| `cyberfield.v1.yaml`、`compose.cyberfield.vm.yml` | 现有契约和 overlay 文件名 |
| `cyberfield` 数据库、`cyberfield-*` 卷、`cf-` 资源前缀、`cfwg0` | 持久身份和运行资源边界，不能当作文本垃圾重命名 |
| `cyberfield_*` 指标、`process.cyberfield_node`、策略名与浏览器存储键 | 消费者、仪表盘和既有客户端兼容 |
| 生成接入文件、`deploy/dsh/skills/cyberfield` | 客户端工具与既有资源路径仍使用旧名 |
| 带旧名的仓库 URL、镜像标签与历史标题 | 实际资源或历史来源；仓库/镜像迁移需单独确认 |

根 Go 模块与服务 Go 模块是不同模块；以前端品牌更名为由修改服务导入路径不属于文档清理。

## 当前 Compose 服务名

| 用途 | Compose 服务 | 兼容源码入口 |
| --- | --- | --- |
| 比赛 API 与控制器 | `api` | `services/match/cmd/cyberfieldd` |
| 能力与观测网关 | `gateway` | `services/match/cmd/cyberfield-gateway` |
| WireGuard 接入 | `access` | `services/match/cmd/cyberfield-wg` |
| 观测查询消费 | `observation-consumer` | `services/match/cmd/cyberfield-obs` |
| 本地归档压缩 | `archive-worker` | `services/match/cmd/cyberfield-archive` |
| 前端入口 | `web` | `deploy/images/web.Dockerfile` |

完整服务和 profiles 以 [`deploy/compose.yaml`](../deploy/compose.yaml) 为准。新实例使用 `.env.example` 中的 `COMPOSE_PROJECT_NAME=sysfield-match`；已有实例必须保留原 project、数据根、数据库和服务身份。

旧实例更名涉及状态迁移与备份，不是简单修改服务名或删除旧目录。备份工具识别旧控制器和 process-exporter 标签，并在角色重复时拒绝继续。恢复要求见[运维指南](operations.md#备份与恢复)。

## 旧服务名升级

保持原 project、数据目录、卷与持久身份。升级前先识别并停止该实例的旧控制器、网关和 WireGuard 数据面，再创建新职责名的服务；禁止两套控制器或 WireGuard 同时运行。`make deploy` 只更新选中服务，**不会替你停止旧服务名产生的孤立容器**。

不要使用 `down --volumes`，不要删除迁移记录或运行目录。操作前按[备份与恢复](operations.md#备份与恢复)保存完整状态；操作后核对服务唯一性、数据库/源 readiness、接入及未完成 journal。Compose 服务键变更不授权更改数据库名、二进制名或运行身份。
