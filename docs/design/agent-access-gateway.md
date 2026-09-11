# Agent 能力网关设计

日期：2026-09-11
状态：待评审
前置：`docs/design/agent-native-and-access.md`（agent 原生）、`docs/design/defense-blue-team.md`（防御侧）、`docs/design/observability-sensor.md`（观测侧）

本文定义 **agent 能力网关**：agent 访问平台服务的**统一受控出口**。它做认证 + 授权 +
白名单 + 反向代理，**不做业务、不做计分**。

## 一、为什么需要

agent 当前访问平台服务是「散端口直连」，没有统一的受控路径：

| 能力 | 现状 | 问题 |
|---|---|---|
| 接入 | 走 CTFd 接入插件（38000） | 地址硬编码在脚本里 |
| 提交 flag | submit-flag 内嵌 cyberfieldd(39880)+CTFd(38000) | 两个 URL 散落 |
| 观测读取 | `GET /v1/assignments/{id}/observations` 是**开放端点**（无 auth） | 蓝队读观测没有受控路径，谁都能读任意 assignment |

网关把这些收敛成一个「带认证 + 白名单」的入口：agent 只认网关一个地址，网关决定它能
碰哪些后端、只读还是写。

## 二、定位与边界

网关是「访问」领域的 **HTTP 接入面**，与现有分层同构：

- `core/access` 拥有租约与 token 语义（谁、何时、哪个环境、授予/吊销）——**不变**。
- `adapter/wireguard` 是 WireGuard 数据面——**不变**。
- `cmd/cyberfield-gateway` 是**新增的 HTTP 接入面**：认证 + 授权 + 反代，是又一个 adapter。

它**不做**：计分（CTFd）、业务逻辑（cyberfieldd/CTFd）、防御操作（蓝队环境内 SSH/sudo）、
观测数据产出（Tetragon → cyberfield-obs）。

## 三、功能清单

| # | 功能 | 说明 | 阶段 |
|---|---|---|---|
| F1 | 统一入口 | agent 只认网关一个地址，不知后端端口 | P0 |
| F2 | 认证 | 复用接入包 contestant token（HMAC stateless） | P0 |
| F3 | 身份白名单 | 按 team/assignment 判定可访问端点 | P0（per-assignment）|
| F4 | 反向代理 | 转发到 cyberfieldd / loki / es / prometheus | P0（cyberfieldd）|
| F5 | 只读约束 | 观测面只放行 GET/query，拒 write/delete | P0 |
| F6 | 审计日志 | 记录谁/何时/调了哪个端点 | 后续 |
| F7 | 限流/配额 | 防 agent 打爆后端 | 后续 |

## 四、授权模型

**P0（本次）**：不做红蓝区分。contestant 只能读**自己 assignment** 的观测（只读），
`per-assignment` 天然隔离队之间。红队读自己的攻击痕迹无害（红队本就知道自己做了什么）；
红蓝区分是「能力边界」而非「安全边界」。

**P1**：按 scenario 元数据区分红蓝——防御赛题的 team 可读观测，攻击赛题禁读。在 scenario
的 `metadata.yaml`（或 `observation.yaml`）声明一个「观测读取」能力位。

## 五、端点契约（P0）

```
GET /v1/assignments/{assignment_id}/observations
    Authorization: Bearer <contestant_token>
    → 200 {observations:[{source, external_ref, occurred_at, metadata}]}
    → 401 无效/缺失 token
    → 403 assignment 不属于该 team
    → 404 assignment 不存在
    → 405 非 GET
```

网关校验后反代到 `cyberfieldd` 的同路径端点（`GET /v1/assignments/{id}/observations`），
响应体契约不变——网关不重写，观测契约仍归 cyberfieldd 所有。

## 六、认证

复用 `core/access` 的 contestant token（`cyberfield.<campaign>.<team>.<hmac>`，HMAC stateless）。
接入包（`/v1/.../package`）新增 `contestant_token` 字段，agent 从接入包拿到它。网关持
`CYBERFIELD_MASTER_KEY` 自行 `VerifyContestantToken`，无 IO、无状态。

与现有 token 的关系：

| token | 用途 | 归属 |
|---|---|---|
| CTFd `team_token` | CTFd attempt 计分 | CTFd |
| contestant token | `/v1/contestant/*` + 网关认证 | CyberField |

## 七、与现有架构的关系

- **observations 表**：`source + external_ref + metadata`，只存引用不存原文。网关反代的
  `ListObservations` 是引用读取，不碰原文（原文在 events.jsonl / loki）。
- **verify-flag**：全局端点（无 auth），P0 不经过网关；P1 收敛进网关（submit-flag 不再
  硬编码 URL）。
- **contestant token**：从 `httpapi/auth.go` 提取到 `core/access/token.go`，httpapi 与网关
  共享，符合「访问是核心领域、token 不是 httpapi 的私有物」的切分。

## 八、演进路径

| 阶段 | 范围 | 触发 |
|---|---|---|
| **P0（本次）** | F1–F5：观测读取网关（反代 cyberfieldd），contestant 只读自己 assignment | 蓝队读观测缺口 |
| **P1** | 接入/提交收敛进网关 + 红蓝区分（scenario 元数据） | P0 稳定 |
| **P2** | LLM 出站统一：NewApi 作为网关的 LLM 后端，统一审计 | 需要统一出站治理 |

## 九、不变式

1. **网关薄**：只认证 + 授权 + 反代，业务在 cyberfieldd/CTFd。
2. **身份 = team/assignment**：不新造「agent 身份」，agent = team（`defense-blue-team.md` 决策）。
3. **观测默认只读**：网关只放行 GET。
4. **不承载计分**：计分仍是 CTFd，网关只反代。
