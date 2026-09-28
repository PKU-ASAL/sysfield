# CyberField 单机容器化部署架构

- 更新日期：2026-09-28
- 代码基线：`8a973ff`
- 状态：现有部署结构与拟新增 OTel 方案对照，**不是所有组件均已实施**。
- 范围：单台 Linux 宿主机上的平台容器、动态演练环境、观测链路与持久化。

## 图例与边界

- 实线：当前已有链路；表示调用或数据流，不表示额外开放的网络权限。
- 虚线：拟新增或可选链路。
- 分组表示职责，不代表已经划分成不同 Docker 网络。
- 平台服务通过 Docker Compose 部署；演练容器由 Sysbox 动态创建。
- VM/Firecracker 是虚拟机实例，不是普通容器；当前 Sysbox 配置未启用对应 provider。
- SysArmor Manager 表示可选部署单元，省略其内部服务和存储依赖，也可以连接已有 Manager。

## 架构概览

下图按系统职责合并容器，省略数据库、端口、网络权限和 exporter。实线表示现有路径，虚线表示拟新增或可选路径；OTel 接管输送后，移除现有直推路径。

```mermaid
flowchart TB
    User["管理员 / 选手"]

    subgraph Machine["单台 Linux 宿主机"]
        Platform["CyberField 平台<br/>Web / API / 接入 / 计分"]
        Orchestrator["Sysbox<br/>环境编排与执行"]
        Lab["演练环境<br/>业务容器；VM 可选"]
        Sensor["平台观测采集<br/>Tetragon / cyberfield-obs / 本地文件"]
        Collector["OTel Collector · 拟新增<br/>读取 / 缓冲 / 转发"]
        Observability["观测存储与展示<br/>Loki / Prometheus / Grafana"]
        SysArmor["SysArmor · 可选<br/>拓扑内 Agent + Manager"]

        Platform -->|创建 / 重置 / 回收| Orchestrator
        Orchestrator -->|管理资源| Lab
        Lab -->|容器事件| Sensor
        Sensor -->|当前直推 Loki| Observability
        Sensor -.->|读取事件文件| Collector
        Collector -.->|拟接管 Loki 输送| Observability
        Platform -->|查询日志与指标| Observability
        Lab -.->|部署 EDR，使用原生流程| SysArmor
    end

    User -->|管理比赛 / 查看结果| Platform
    User -->|WireGuard 访问| Lab
```

CyberField 管比赛和接入，Sysbox 管环境，OTel 拟接管平台日志输送，SysArmor 保持自身 EDR 管理流程。指标采集沿用现有 Prometheus 链路，概览中省略具体采集器；SysArmor 不要求经 OTel 中转。VM 的 guest 内采集方案仍需单独接入。

## 详细部署架构

```mermaid
flowchart TB
    Browser["管理员 / 选手浏览器"]
    Player["选手终端 / Agent"]

    subgraph Host["单台 Linux 宿主机"]
        direction TB

        subgraph Control["平台服务 · Docker Compose"]
            Web["web<br/>Nginx + React 静态资源<br/>入口 :39888"]
            API["cyberfieldd<br/>比赛 / 身份 / 计分 / 环境生命周期"]
            Gateway["cyberfield-gateway<br/>观测查询鉴权"]
            DB[("CyberField PostgreSQL")]
            SAPI["sysbox-api<br/>环境编排 API"]
            SDB[("Sysbox PostgreSQL")]

            Web -->|业务 API / 登录| API
            Web -->|观测查询| Gateway
            API --> DB
            Gateway --> DB
            API -->|创建 / 重置 / 销毁| SAPI
            SAPI --> SDB
        end

        subgraph Privileged["接入与执行 · 具有宿主机访问权限的容器"]
            SAgent["sysbox-agent<br/>privileged · host network/PID"]
            WG["cyberfield-wg<br/>host network · NET_ADMIN · TUN<br/>WireGuard UDP :39820"]
            Tetragon["Tetragon<br/>privileged · host PID<br/>宿主机 eBPF 采集"]

            SAgent -->|注册 / 领取执行任务| SAPI
            SAgent --> SDB
            API -->|签发 / 撤销 peer| WG
        end

        subgraph Environments["动态演练环境 · Sysbox 创建，按拓扑隔离"]
            DockerNodes["Docker / Sysbox 业务容器"]
            VMNodes["VM / Firecracker<br/>可选扩展，当前配置未启用"]
            EDR["SysArmor Agent<br/>按需安装在业务节点 / guest 内"]
            Manager["SysArmor Manager 部署单元<br/>可选，内部依赖省略"]

            DockerNodes -.->|安装| EDR
            VMNodes -.->|安装| EDR
            EDR -.->|原生注册 / 上报 / 策略与响应| Manager
        end

        SAgent -->|创建与管理| DockerNodes
        SAgent -.->|启用对应 provider 后| VMNodes
        WG -->|隧道转发| DockerNodes
        WG -.->|配置对应路由后| VMNodes
        DockerNodes -->|宿主内核事件| Tetragon

        subgraph Telemetry["平台观测 · Docker Compose"]
            Obs["cyberfield-obs<br/>Tetragon 来源解析 / 按 topology 分流"]
            Files[("宿主机事件目录<br/>events.jsonl")]
            OTel["OTel Collector · 拟新增<br/>filelog / 解析 / 队列 / 重试"]
            OTelState[("拟新增持久卷<br/>读取位置 / 发送队列")]
            Loki[("Loki + 持久卷")]
            Grafana["Grafana + 持久卷"]

            Tetragon -->|事件流| Obs
            Obs -->|写入| Files
            Obs -->|当前直推，切换后移除| Loki
            Files -.->|只读挂载 / 持续读取| OTel
            OTel -.-> OTelState
            OTel -.->|OTLP，配置标签映射| Loki
            Grafana -->|日志查询| Loki
        end

        Gateway -->|限定 topology 查询| Loki
        Web -->|/grafana/| Grafana

        subgraph Metrics["指标与 SLA · 保留现有链路"]
            Exporters["指标容器（图中合并）<br/>cyberfield-process-exporter<br/>resource-exporter<br/>node-exporter"]
            SLA["sla-collector<br/>探测目标发现"]
            Blackbox["blackbox-exporter<br/>host network"]
            Prom[("Prometheus + 持久卷")]

            Prom -->|抓取指标| Exporters
            Prom -->|获取探测目标| SLA
            Prom -->|触发探测并抓取结果| Blackbox
        end

        Tetragon -->|进程事件，仅 process-exporter| Exporters
        SLA -->|场景配置| API
        SLA -->|环境地址| SAPI
        Blackbox -->|服务可用性探测| DockerNodes
        API -->|仪表盘指标查询| Prom
    end

    Browser -->|HTTP :39888| Web
    Player -->|WireGuard| WG
```

## 三条主要路径

| 路径 | 链路 |
|---|---|
| 管理环境 | 浏览器 → Web → CyberField → Sysbox API / Agent → 演练节点 |
| 参与演练 | 选手终端 → WireGuard → 演练节点 |
| 查看观测 | Tetragon → obs → 文件 → OTel（拟新增）→ Loki；浏览器通过 Gateway 查询 |

图中 Gateway 链路对应 `/v1/assignments/{id}/observations/stream`。普通 `/observations` 引用查询当前仍由 cyberfieldd 处理；其索引写入与历史查询能力尚待补齐。

## OTel 引入范围

第一阶段增加一个 Collector 容器和运行状态持久卷，读取现有事件文件，接管文件到 Loki 的输送。验证通过后关闭 `cyberfield-obs` 原有 Loki 直推，避免同一批事件重复进入后端。

需要显式配置文件读取位置持久化、发送队列、重试，以及与现有 `topology`、`event_type` 查询兼容的标签映射。相关配置尚未加入 Compose。

SysArmor 保持 Agent ↔ Manager 原生流程；是否向平台观测链路导出选定数据，按具体场景决定。Prometheus 继续使用当前指标采集方式，本阶段不迁移指标链路。

## 持久化与部署注意事项

| 数据 | 当前或拟用存储 | 用途 |
|---|---|---|
| CyberField 数据库 | `cyberfield-pg` | 比赛、身份、成绩、环境状态 |
| Sysbox 数据库 | `sysbox-postgres-data` | 编排状态 |
| Sysbox 工作目录与缓存 | 宿主机绑定目录 | workspace、agent 身份、资源缓存 |
| 原始事件文件 | `CYBERFIELD_DATA_DIR` 对应宿主机目录 | 事件原文；正式轮转与保留策略待补齐 |
| OTel 读取位置与队列 | 拟新增持久卷，名称待实施时确定 | 中断恢复，不替代历史归档 |
| Loki / Prometheus / Grafana | 各自的命名卷 | 日志查询、指标、展示配置 |
| SysArmor 数据 | 按所选 Manager 部署定义 | 不包含在当前 CyberField Compose 内 |

- `sysbox-agent`、`cyberfield-wg`、Blackbox 使用 host network；Tetragon 使用 host PID 并访问宿主内核。
- `cyberfield-obs` 挂载 Docker socket 解析来源；拟新增的 OTel filelog 路径只需读取事件文件及写入自身状态卷，不因此增加 Docker socket 权限。
- 图中端口使用当前默认值，不是公网暴露建议；以环境变量、防火墙和实际 Compose 配置为准。
- VM/Firecracker 需要启用对应 provider、准备宿主运行条件及 guest 内采集方案。宿主 Tetragon 链路不能直接替代 guest 内事件采集。
- 分组不是网络隔离实现；拓扑内 EDR 连接 Manager 或其他观测接收端时，需要按现有网络规则配置受限通路。

## 配置依据

- [Compose 总入口](../../deploy/compose.yaml)
- [CyberField 平台服务](../../deploy/cyberfield/docker-compose.yaml)
- [Web 容器](../../web/docker-compose.yaml) 与 [Nginx 路由](../../web/nginx.conf)
- [Sysbox API 与数据库](../../deploy/sysbox/compose.yml)
- [Sysbox Agent](../../deploy/sysbox/compose.agent.yml) 与 [provider 配置](../../deploy/sysbox/sysbox.yaml)
- [Tetragon](../../deploy/tetragon/docker-compose.yaml)
- [Prometheus 采集配置](../../deploy/cyberfield/prometheus.yml)
- [Grafana](../../deploy/grafana/docker-compose.yaml)

后续变更 Compose 或实施 OTel 时，同步更新本图的实线/虚线状态、持久化说明和配置依据。
