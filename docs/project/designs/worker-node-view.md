---
title: 管理端节点视图设计
description: 让管理员在管理端看到每台 worker 的状态、容量、负载和观测健康的设计。
---

# 管理端节点视图设计

状态：**设计草案，未实现**。只有目标、数据来源和取舍，没有代码。实现前需要先对[待定问题](#待定问题)做决定。

## 问题

多 worker 部署里，后端已经知道每台 worker 的登记、容量、是否被 cordon、是否在应答、还剩多少 CPU 和内存，但**管理端一处也不展示**：

- 菜单里没有 worker 页面，也没有对应接口。登记、容量、cordon 只能用 `./sysfield worker list` 看。
- 「平台概况」的「观测归档」卡片在纯控制面上写「本实例未启用观测采集」。原因是 `SYSFIELD_OBSERVATION_EXPECTED` 按**控制面自己的** `PROFILES` 推导（纯控制面为空），而 worker 的观测其实是开着的。文档已承认「纯控制面的观测健康只反映本机」，但页面文案会让管理员以为整个实例没开观测。
- 「资源分析」「资源用量」「CPU/内存使用率」是单机口径。控制面 Prometheus 的静态抓取目标是 `node-exporter:9100`、`tetragon:2112`、`process-exporter:39891` 等本机服务名，纯控制面上这些目标本来就是 down；worker 上的 `resource-exporter` 根本没有容器用量接口（见下文第 3 节）。只有 SLA 探测是多机的（`sla-collector` 按登记表生成探测目标）。
- 结果：一个已经有两台 `active` worker、观测与 SLA 都开着的实例，管理端看起来像「什么都没有」。

证据来自 2026-11-25 的真实 lab（1 控制面 + 2 worker，`./sysfield worker list` 显示两台 `active`，管理端「平台概况」全部「暂无采样」）。

## 目标与非目标

目标：

1. 管理员在管理端一眼看到每台 worker 的**登记状态、可用性、容量与占用、剩余资源、观测源健康、SLA 探测状态**。
2. 未知就是未知：探测失败显示「无法读取」，不显示 0，也不推断为健康或故障。
3. 平台概况里的观测卡片在多机部署下不再误报「未启用」。
4. 资源面板能反映 worker 上的真实负载。

非目标（本设计不做）：

- 在页面上做 cordon、uncordon、retire、capacity、add。这些仍走 `./sysfield worker`（有审计与回填逻辑，且 `worker add` 需要 join 文件里的令牌，不适合经浏览器传递）。
- 迁移、重新放置环境。放置一经记录不再改变（见[多宿主运行](../../concepts/workers-and-placement.md)）。
- 替换 Grafana。

## 后端已经有什么

| 信息 | 来源 | 现状 |
| --- | --- | --- |
| 名字、容量、cordon | 注册表（数据库） | `Fleet.Workers` 已带 `Capacity`、`Cordoned` |
| 是否应答 | 对每台 worker 的 Sysbox 做能力探测 | `Fleet.Workers` 的 `Available`，并发探测、短超时、突发共享缓存（`probeTTL`） |
| 剩余 CPU/内存 | worker 的 Sysbox 容量接口 | `placement.Room`，读取失败为 `nil`（未知） |
| 登记状态、版本、观测/SLA 开关、场景版本是否到位 | 注册表 | `worker list` 已输出，管理端接口没有 |
| 每台 worker 上的存活环境数 | 放置记录 | 放置决策已使用（`Load`），没有对外 |
| 观测源健康 | 各 worker 的观测读端 | 控制面只在 `SYSFIELD_OBSERVATION_EXPECTED` 为真时读**本机**的源 |
| 资源指标 | 各 worker 的 `resource-exporter` | 控制面 Prometheus 不抓取 |

结论：展示一张节点表所需的**数据大部分已在后端内存或数据库里**，缺的是一个只读接口、一个页面，以及让控制面能读到各 worker 的观测与资源指标。

## 设计

### 1. 只读接口

`GET /v1/platform/workers`（管理员），每台 worker 一项：

```jsonc
{
  "workers": [{
    "name": "worker-a",
    "registry_state": "active",         // pending | active | retired（来自注册表）
    "cordoned": false,
    "capacity": 0,                      // 0 表示交给 worker 自己的准入
    "environments": 3,                  // 放置记录中尚未证明释放的环境数
    "runtime": {                        // 本次探测的结果
      "state": "ok",                    // ok | unreachable | unknown
      "checked_at": "2026-11-25T11:50:00Z",
      "error": ""                       // 仅 unreachable：原因，不含令牌或内部地址
    },
    "room": {                           // 读取失败时整个字段为 null
      "cpu_millis": 6000, "total_cpu_millis": 8000,
      "memory_bytes": 5368709120, "total_memory_bytes": 8589934592
    },
    "observation": { "enabled": true, "source_ready": true, "reason": "" },
    "sla": { "enabled": true },
    "scenario_revisions": "in_place"    // in_place | pending
  }]
}
```

规则：

- 探测复用 `Fleet.Workers` 的缓存，不对每次页面刷新各发一轮探测。缓存期内返回 `checked_at`，让页面能显示数据新旧。
- 某台 worker 探测失败，只影响它那一行：`runtime.state=unreachable`，`room=null`；**整个接口仍返回 200**。这与路线图里「列表接口在 worker 失联时整体 500」是同一个原则的另一半，两项应一起落地（见[相关事项](#相关事项)）。
- `runtime.state=unknown` 表示这轮没有结论（超时但无法判定），与 `unreachable` 区分。
- 响应里不放令牌、Sysbox 内部 URL 或 join 文件内容。

### 2. 页面

管理端菜单加「节点」，列表一行一台 worker：

- 状态徽标：`active` 且 `ok` 为正常；`cordoned` 单独标出；`unreachable`/`unknown` 用不同颜色并附原因；`pending` 提示场景版本回填中。
- 容量条：`environments / capacity`（容量为 0 时只显示环境数）；CPU、内存剩余占比，`room=null` 时显示「未知」。
- 观测、SLA 各一个状态点。
- 「更新于 hh:mm:ss」取自 `checked_at`，探测失败时保留最后一次成功的数据并标明过期，而不是清空。
- 加载中、空、失败三种状态分开显示（遵守[前端规则](../../development/frontend.md)）；请求走现有 Cookie/CSRF 客户端与 `useResource`，业务逻辑不进路由组件。

「平台概况」的「观测归档」卡片：

- 纯控制面（`SYSFIELD_OBSERVATION_EXPECTED=false`）且注册表里有开了观测的 worker 时，不再写「本实例未启用观测采集」，改为「观测在 worker 上采集，见节点页」并链接过去。
- 本机确实没有任何观测时才保留原文案。

### 3. 资源与观测指标

先说现状，因为它决定了方案（2026-11-25 真实 lab 核实：1 控制面 + 2 worker、2 个环境在 worker 上运行，「比赛概览」「平台概况」的资源面板仍全部「暂无采样」）：

- 资源面板读控制面 Prometheus 的 `sysfield_resource_*{job="resource-exporter"}`，由 `resource-exporter` 的 `/metrics` 提供。
- 这个接口**只在带控制库的实例上存在**：它读本机 Docker 的容器用量，再用数据库里的 assignment 记录把容器对应到比赛和队伍（`services/match/cmd/resource-exporter/main.go`）。
- worker 上的 `resource-exporter` 没有数据库凭据，只提供子网库存和观测配置；实测 `/metrics`、`/runtime-metrics` 都是 404。
- 因此纯控制面的 exporter 看不到任何容器，**多机部署下环境的 CPU 与内存用量没有采集链路**。这不是配置遗漏，是结构缺口。

**生产（vpc2，node01 控制面、node02/03 worker，2026-11-25 只读核对）为什么有数据：它和仓库里的部署不一样。**

- 生产的 Prometheus 用的是手改过的 `prometheus.yml`：`resource-exporter` 作业的目标写成两台 worker 的 `10.21.1.8:39892`、`10.21.1.15:39892`，`node-exporter` 也抓 worker 的 9100。仓库里同名作业只抓控制面自己的 `resource-exporter:39892`，没有 worker 目标。
- 生产 worker 上的 `resource-exporter` 被配置了 `SYSFIELD_DATABASE_URL`、`SYSBOX_URL`、`SYSBOX_API_TOKEN`，因此以「带控制库」的形态运行，才有 `/metrics`。仓库的 [worker 栈](../../../deploy/worker/compose.yaml) 有意不给 worker 数据库凭据，只提供子网库存。
- node01 上还运行着 `postgres-ro-gateway`，仓库里没有这个服务。推测 worker 经它只读访问控制库，但没有核对连接串的目标（只看了变量名，没有读值）。
- 也就是说，生产的资源数据靠一套**没有进仓库的手工配置**得到。按仓库文档部署的纯控制面加远程 worker，**拿不到**这些数据；本设计要补的就是把这套能力正式化。

所以「按仓库部署让控制面去抓 worker 的 exporter」做不到，需要先补 worker 侧能力。

选项：

- **A0. 把生产现状正式化**：worker 的 exporter 带控制库只读连接，控制面抓取它。最快，但让 worker 持有控制库凭据（经只读网关），与「worker 不持有控制面数据库凭据」的现有规则冲突，需要明确修改该规则并评估风险。
- **A. worker 侧新增只读的容器用量接口**，按 Sysbox 的拓扑标识给出每个容器的 CPU 与内存（不带数据库凭据，不认识比赛和队伍），控制面抓取后再按自己的放置记录把拓扑映射到比赛、队伍，写成现有的 `sysfield_resource_*` 指标。职责符合「控制面决定意图、worker 报告事实」。新增的是 worker 端口与接口，需要把它对控制面开放并写进网络要求。
- **B. 页面上的资源数据由接口向各 worker 现取**。不依赖 Prometheus，但每次刷新都打到 worker，也没有历史，资源历史图无法实现。
- **C. 本阶段不做指标**，只做节点表（来自探测的 `room`）和观测卡片。

建议：第一阶段做 **C**，把 A 作为独立的大项立项，A 要改 worker 的 exporter、控制面的抓取与映射，不是配置变更。B 会让页面刷新直接压到 worker 上，与「控制面不应放大对 worker 的访问」冲突。

在 A 落地之前，管理端的资源面板在多机部署下应该明确显示「资源采样尚未覆盖 worker 上的环境」，而不是「暂无采样」，后者会让管理员以为是环境还没起来。

### 4. 观测健康按 worker 显示

每台 worker 的观测读端已经由控制面经 gateway 写入口和读端使用；节点接口的 `observation.source_ready` 沿用 worker 读端自己报告的 `ready` 与 `reason`（与本机的 `observationHealth` 同一结构），读取失败是 `unreachable`，不是「未启用」。

## 失败语义

| 情形 | 表现 |
| --- | --- |
| 某台 worker 不应答 | 该行 `unreachable`，其余照常；接口 200 |
| 探测超时无结论 | `unknown`，不算故障也不算健康 |
| 容量接口失败（旧版 Sysbox） | `room=null`，页面显示「未知」；**不让这台 worker 变成不可用**（与 `placement.Choose` 一致） |
| 注册表为空 | 空列表，页面显示「还没有 worker，见部署指南」 |
| 数据库不可读 | 502，页面显示失败状态而非空列表 |

## 实施阶段

1. **后端接口 + 单元测试**：新增 `handleListWorkers`，数据来自 `Fleet.Workers`、注册表与放置计数；测试覆盖：全部正常、一台不应答仍 200、`room=null`、注册表空、响应不含令牌。
2. **前端「节点」页 + 观测卡片文案**：三态分离的测试、`unreachable` 与 `unknown` 的显示、`room=null` 显示「未知」。
3. **真实栈证据**：在持久 lab（1 控制面 + 2 worker）里停掉一台 worker，页面显示 `unreachable` 而其余仍可见，恢复后回到正常；截图归档。
4. **指标（选项 A）**：worker 侧容器用量接口、控制面抓取与拓扑到比赛/队伍的映射，作为独立的大项另立，含部署网络要求。

每阶段单独一个 PR，描述写明触发条件、前后行为和证据。

## 相关事项

- 路线图「列表接口在 worker 失联时整体 500」：本设计的接口按「单行失败不拖垮整体」设计，该事项修复后两者对失联 worker 的行为一致。
- 接口是新增，不改既有接口契约，旧前端不受影响。

## 待定问题

1. 第一阶段是否只读？本设计建议只读，写操作留在 `./sysfield worker`。
2. 环境数的口径：只算「存活」，还是同时显示「待释放」？建议两个数分开显示，避免管理员把「待释放」当成容量已空出。
3. 资源指标（选项 A）要在 worker 上新增接口并对控制面开放端口，是否立为独立大项？第一阶段在多机部署下资源面板应显示什么文案？
4. 管理端节点页是否需要对非超级管理员可见？本设计按 `requireAdmin`（与资源接口一致）。
