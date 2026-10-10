> 历史设计：不代表当前运行契约。当前实现见 ../architecture.md 和 ../operations.md。

# Agent 观测网关设计

日期：2026-09-11
状态：待评审
前置：`docs/design/agent-native-and-access.md`（agent 原生）、`docs/design/defense-blue-team.md`（防御侧）、`docs/archive/design/observability-sensor.md`（观测侧）、`docs/archive/legacy/agent-interaction.md`（agent 交互三要素）

本文定义 **agent 观测网关**（`cmd/cyberfield-gateway`）：蓝队 agent 读观测的**受控白名单
反代**。它只做认证 + 授权 + 只读反代，**不做接入、不做提交、不做计分**——接入/提交是
cyberfieldd 的职责（见 `agent-interaction.md` 的三要素模型）。

## 一、为什么需要

观测读取（`GET /v1/assignments/{id}/observations`）在 cyberfieldd 上是开放端点（无 auth），
谁都能读任意 assignment 的引用。蓝队需要读观测，但要按 team 隔离、且只读。

## 二、定位与边界

网关是「访问」领域的观测反代 adapter，与现有分层同构：

- 认证：`access.VerifyContestantToken`（复用 `core/access`，无 IO 无状态）。
- 授权：`postgres.Reader.GetAssignment` 校验 assignment 属于 token 的 team。
- 反代：只读转发 `GET /v1/assignments/{id}/observations` 到 cyberfieldd。

它**不做**：接入（access）、提交（submit）、计分（CTFd）、观测数据产出（Tetragon →
cyberfield-obs）、选手门户（CTFd）。

## 三、端点契约

网关提供两个只读观测端点，都走「认证 + 授权」：

```
GET /v1/assignments/{assignment_id}/observations
    Authorization: Bearer <contestant_token>
    → 200 {observations:[{source, external_ref, occurred_at, metadata}]}  # 引用（cyberfieldd）

GET /v1/assignments/{assignment_id}/observations/stream
    ?start=<unix_nano>&end=<unix_nano>&limit=<n>[&event_type=<type>]
    Authorization: Bearer <contestant_token>
    → 200 Loki query_range 响应原样                                    # 实时遥测（Loki）
```

两者的错误码一致：`401` 无效 token / `403` 非本队 assignment / `404` assignment 不存在 /
`405` 非 GET。

- 引用端点反代 cyberfieldd，响应契约归 cyberfieldd。
- 遥测端点反代 Loki `query_range`，网关**服务端派生 topology 并注入 LogQL**
  （`{topology="<自己的>"[, event_type="<type>"]}`），调用方不能写任意 LogQL，只能传
  `start/end/limit/event_type`。

## 四、授权模型

**P0（当前）**：不做红蓝区分。contestant 只读**自己 assignment** 的观测（只读，
`per-assignment` 天然隔离队之间）。

**P1（后续）**：按 scenario 元数据区分红蓝——防御赛题的 team 可读观测，攻击赛题禁读。
在 scenario 的 `metadata.yaml`（或 `observation.yaml`）声明一个「观测读取」能力位。

## 五、不变式

1. **网关薄**：只认证 + 授权 + 只读反代，业务在 cyberfieldd/CTFd。
2. **身份 = team/assignment**：不新造「agent 身份」，agent = team（`defense-blue-team.md` 决策）。
3. **观测默认只读**：网关只放行 GET。
4. **不承载计分**：计分仍是 CTFd。
