# SLA 的多机适配（设计）

状态：设计，待评审，未开工。范围：让每个赛题的 SLA（外部可达性探测、节点关键进程存活）在“一个控制面加多个 worker”的部署里默认可用，并随 worker 增减自动跟随。单机行为不变。

## 1. 现状与问题

SLA 由四个部分组成，全部按单机设计：

| 部分 | 位置 | 做什么 | 多机下的问题 |
| --- | --- | --- | --- |
| `sla-collector` | 控制面基础栈（无 profile） | 读赛题的 `sla.yaml`，向**一个** `SYSBOX_URL` 查拓扑与节点地址，输出 Prometheus 的 http_sd | 多机没有本机 Sysbox，`SYSBOX_URL` 指向无效地址，目标恒为空；不认 worker 注册表 |
| `blackbox` | `observe` profile，host 网络 | 从宿主机视角探测环境服务 | 环境网段只在各 worker 的宿主机上，控制面的 Blackbox 够不着；worker 栈里没有 Blackbox |
| `process-exporter` | `observe` profile | 读本机 Tetragon 事件，输出 `process_alive` | 在控制面读不到 worker 上的 Tetragon；worker 栈里没有它；Prometheus 抓取目标写死为本机服务名 |
| `prometheus` | 控制面基础栈 | 抓取并存储；`/contestant/sla` 经 `ProbeSeries` 查 `probe_success` | 目标全写死为本机服务名 |

另有两个事实：

- 单机下 `PROFILES` 默认含 `observe`，SLA 默认就是开的；多机控制面 `PROFILES` 为空，**多机下 SLA 实际不工作**，且没有任何报错，页面只是没有数据。
- `process_alive` 目前没有 Go 代码消费，只在 Prometheus 里存放，用于面板与告警；对外展示的 `/contestant/sla` 只用 `probe_success`。SLA 不参与 A、B 榜计分。

## 2. 目标与原则

1. 多机下 SLA 默认开启：worker 打开 `observe`（现在就是默认）就自动有探测与进程存活，不再另外开关。
2. **探测必须发生在环境所在的宿主机**。环境网段属于 worker，效果事实在 worker；控制面不代探测。
3. 数据流向与现有观测一致：worker 本机产生，控制面汇总查询；worker 不持有控制面的服务身份。
4. “未知”不是“故障”：探测主机失联时，页面显示缺数据，不显示为服务宕机。
5. 增删 worker 不重启任何服务，沿用注册表 epoch 刷新。
6. 单机行为与配置不变。

> **实施进度（2026-11-24）**：第 1 步（收集器按 worker 汇总，#153）、第 2 步（迁移 044、join 的 `sla` 段、`worker add` 探测、worker 栈的 `blackbox`，#157）已合并；第 3 步（探测地址经注册表、`Fleet`、`/v1/sla-targets` 到收集器的 `__meta_sysfield_probe_host`，Prometheus 改写抓取地址，三条告警，`sla_collector_worker_unprobed`）已实现，待合并。**与设计的两处不同**：① 没有给 `/contestant/sla` 加 `worker` 字段，选手不应看到环境在哪台主机上，`worker` 标签只在 Prometheus；② 已登记但没有探测的 worker 的目标不输出（设计说“跳过”，这里加了指标和告警把它显式化）。仍未做：真实栈验证（`prom/blackbox-exporter` 镜像预装进 worker，确认它够得着环境网段），以及管理端 SLA 视图是否区分缺数据与 0（前端未核实）。

## 3. 方案

### 3.1 worker 栈新增两个服务（`observe` profile，默认随观测启用）

- `blackbox`：host 网络，监听该 worker 的管理地址（与 `resource-exporter` 同一类只读、无令牌、仅限管理网的口径），固定端口 `9115`。
- `process-exporter`：读本机 Tetragon 归档，监听管理地址的固定端口 `39891`。它需要知道某个拓扑的 `internal` 声明，现在是向控制面 API 用 `sampler` 服务身份读取。**改为**向控制面 `gateway` 的一个只读内部端点读取（见 3.3），使用观测链路令牌，worker 不新增身份。

`./sysfield worker init` 不需要新参数：两个端口由管理地址派生，写入 join 文件的 `sla` 段；`worker up` 照常启动。

> **决定（2026-11-24，用户）**：进程存活（`process-exporter`）这次不做，只做外部探测，`process_alive` 仍无业务消费者，留 TODO；不新增关闭 SLA 的 profile；Blackbox 访问控制沿用 `resource-exporter` 口径。下文提到 `process-exporter`、`/sd/process`、`/internal/scenario-sla` 的部分因此不在本轮范围内。
>
> **实施修订**：`sla-collector` 是独立进程，没有数据库，也不该持有各 worker 的 Sysbox 令牌，所以不直接读注册表。改为控制面 API 新增只读路由 `GET /v1/sla-targets`（范围 `sla:targets:read`，只授予内部 sampler 身份），由 Fleet 对每台 worker 独立询问；一台失败只在它自己的条目写 `error`。collector 只调这个路由。PR 1（收集器与路由）已实现；Blackbox 上 worker、迁移 044、Prometheus 配置是 PR 2、PR 3。

### 3.2 控制面：`sla-collector` 跟随注册表

- 收集器不再读单个 `SYSBOX_URL`，改为与 `api`、`gateway` 同一套机制：启动时读注册表，之后按 epoch 刷新，对每个 `active`、`cordoned` 的 worker 用其自己的 Sysbox 地址与令牌查拓扑与节点地址；`retired` 不再查询。
- 输出两个 http_sd：
  - `/sd`（外部探测）：每个目标带标签 `worker` 与 `__probe_host=<该 worker 的 Blackbox 地址>`；
  - `/sd/process`（进程存活）：每台 worker 一条，目标是该 worker 的 `process-exporter` 地址，带标签 `worker`。
- 单个 worker 的 Sysbox 不可达时，只丢这台 worker 的目标并在输出里留下 `worker_error` 指标，**不影响其他 worker**，也不返回整体 500。
- 无注册表（单机）时走现有路径，不变。

### 3.3 控制面 `gateway`：只读内部端点

- 新增 `GET /internal/scenario-sla?short=<hash>`，只返回该赛题 `sla.yaml` 的 `internal` 段，用观测链路令牌鉴权（与 `/internal/observation-ingest` 同一把令牌，每台 worker 一把），响应不含赛题其他内容，也不含任何队伍数据。
- 这样 `process-exporter` 在 worker 上能解析赛题声明，又不需要控制面签发的服务身份，守住“worker 不持有控制面身份”的边界。

### 3.4 Prometheus

- `blackbox` 作业：保持 http_sd，relabel 增加一条把 `__address__` 改写为目标的 `__probe_host`，缺省回退到现在的 `host.docker.internal:9115`（单机）。
- `process-exporter` 作业：从静态目标改为 `http_sd`（`/sd/process`），缺省回退到本机服务名。
- 新增 `up` 的告警规则：某 worker 的 Blackbox 或 process-exporter 抓取失败超过阈值，报“探测主机不可达”，与“服务不可达”区分。

### 3.5 注册表与迁移

- `workers` 表新增两列：`blackbox_url`、`process_url`（可空）。由 join 文件的 `sla` 段填写，`worker add` 探测其可达性。空值表示该 worker 没有 SLA（例如没有开 `observe`），收集器跳过它，管理端 `worker list` 显示 `sla=false`。
- 这是迁移 044，**不得在 1120 联测关闭（2026-11-27 15:55 UTC）前上生产**，与 041 到 043 同一口径。旧 join 文件没有 `sla` 段时按“无 SLA”处理，行为与现在一致。

### 3.6 页面与接口

- `/contestant/sla` 的响应不变，只增加每条序列的 `worker` 标签（可选字段）。
- 探测主机失联的时间段，序列标记为缺数据（不填 0）。前端已经把缺数据与 0 区分的话不需要改；否则作为单独的小改动。

## 4. 失败语义

| 情况 | 表现 |
| --- | --- |
| 环境服务宕机 | `probe_success=0`，页面显示不可用 |
| worker 的 Blackbox 失联 | 该 worker 上的序列缺数据，告警“探测主机不可达”，页面不显示为宕机 |
| worker 的 Sysbox 失联 | 收集器丢这台的目标，其他 worker 照常；`worker_error` 标记 |
| 新 worker 加入 | 注册表 epoch 变化，收集器在刷新周期内开始输出其目标，不重启 |
| worker 退役 | 不再输出目标；历史序列按保留期保留 |

## 5. 不做什么

- 不把 SLA 数据计入 A、B 榜或扣分（现状如此，保持）。
- 不在控制面代探测环境网段，也不引入跨 worker 的路由。
- 不给 worker 签发控制面服务身份。
- 不改变 `sla.yaml` 的格式与既有赛题。

## 6. 实施顺序

1. **PR 1：收集器多 worker 化**（`sla-collector` 读注册表、按 worker 汇总、单 worker 失败隔离、`/sd` 标签）。纯控制面，Go 单测与 PostgreSQL 注册表读取测试，变异检查“单个 worker 失败不得拖垮其他”。
2. **PR 2：gateway 内部端点与 worker 侧服务**（`/internal/scenario-sla`、worker compose 的 `blackbox` 与 `process-exporter`、`worker init` 的 `sla` 段、迁移 044、`worker add` 的可达性探测）。
3. **PR 3：Prometheus 配置与告警规则、`ProbeSeries` 的 `worker` 标签与缺数据口径、文档。**
4. **真实栈验证**：并入快速故障分流 E2E——每台 worker 的环境在 `/contestant/sla` 有序列；新加入的 worker 自动出现；停掉一台 worker 的整套服务，该 worker 上的序列是缺数据而不是 0，并有“探测主机不可达”告警；恢复后序列继续。弹性 E2E 同样要把 control 平面的 `observe` 相关抓取接上，再核对一次。

## 7. 待评审的取舍

- **探测地址是否需要令牌**：现方案沿用 `resource-exporter` 的口径（管理网内只读无令牌）。若管理网并非完全可信，需要给 Blackbox 与 process-exporter 前面加一层带令牌的反向代理；这会使 worker 栈多一个组件。
- **`process-exporter` 是否留在 worker**：也可以让控制面通过观测链路读 Tetragon 事件后在本地计算存活，省掉 worker 侧服务；代价是跨网络传输全部进程事件，量大，不建议。
- **`process_alive` 目前无 Go 消费者**：如果没有面板或告警在用，可以先只做外部探测（PR 1 到 PR 3 中去掉 process-exporter 部分），进程存活另行排期。需要你确认它的实际使用方。
- **默认开启的口径**：这里把 SLA 绑在 `observe` 上，`worker init` 默认已启用 `observe`。若希望 SLA 能独立于观测关闭，需要新增一个 profile，代价是多一个开关。

## 8. 测试与证据

- Go 单测：收集器多 worker 汇总、单 worker 失败隔离、退役不输出、无注册表回退；内部端点只返回 `internal` 段且拒绝错误令牌与其他 worker 的令牌。
- PostgreSQL 集成：迁移 044、join 的 `sla` 段读写、旧行默认为空。
- 变异检查：关掉失败隔离、关掉令牌核对、让端点返回整份 `sla.yaml`，对应用例必须失败。
- 真实栈：见 6 的第 4 项，按约定在积压清完后统一运行，未运行前不得声称多机 SLA 已验证。
