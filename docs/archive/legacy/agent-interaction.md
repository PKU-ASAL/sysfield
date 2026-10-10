> 历史设计：不代表当前运行契约。当前实现见 ../architecture.md 和 ../operations.md。

# Agent 交互模型

日期：2026-09-11
状态：待评审
前置：`docs/design/agent-native-and-access.md`（agent 原生）、`docs/archive/legacy/agent-access-gateway.md`（观测网关）

本文定义 agent（dsh）与平台交互的**三要素模型**：token 说「谁」，assignment_id 说「哪个
靶场」，flag 是「提交的东西」。三者正交，skill 通用、只吃这三个参数，team 差异收敛到
token 一个点。

## 一、三要素模型

```
token（谁）          = contestant_token，每个 team 一个，由用户提供给 agent
assignment_id（哪个靶场） = 环境实例唯一标识，access / submit / observe 统一用它
flag（提交的值）      = 拿到的东西
```

一个 team 在一个 campaign 里可能有多道题，光有 token 分不清要连哪个环境、提交哪道题的
flag——所以「靶场」必须有独立标识 `assignment_id`。`assignment = (campaign, team, scenario)`
的一个环境实例，天然就是「靶场」的最精确标识。

## 二、token 模型：contestant_token 唯一，team_token 平台内部化

agent 只持 **contestant token**（`cyberfield.<campaign>.<team>.<hmac>`，HMAC stateless，
由 `core/access` 签发/校验）。它标识「哪支队伍」。

计分所需的 CTFd captain token（`team_token`）是**平台内部数据**：接入时由 package 组装落库
（`team_tokens` 表，含 `team_token` + `flag_name→challenge_id` 映射），提交时由 cyberfieldd
读回、内部调 CTFd attempt。agent 从头到尾不持有、不感知 team_token。

| token | 谁签发 | 用途 | agent 是否持有 |
|---|---|---|---|
| contestant_token | cyberfield（masterKey）| 认证 + 授权（访问/提交/观测）| ✅ 唯一持有 |
| team_token | CTFd（generate_user_token）| 计分（CTFd attempt）| ❌ 平台内部 |

## 三、三个交互

| 交互 | 端点 | 入参 | 出参 |
|---|---|---|---|
| 接入 | `POST /v1/contestant/assignments/{id}/package` | token + assignment_id | wg 配置 + 题面 |
| 提交 | `POST /v1/contestant/assignments/{id}/submit` | token + assignment_id + flag | `correct`/`incorrect` |
| 观测 | `GET /v1/assignments/{id}/observations`（经网关）| token + assignment_id | observations 引用 |

接入/提交都在 cyberfieldd 上（`requireContestant` 认证 + 归属校验）；观测经网关（观测白名单，
见 `agent-access-gateway.md`）。submit 内部：`identifyValue` 判定 flag 归属 → 读 team_token →
CTFd attempt 记分，防串题（反查出的 assignment_id 必须等于请求的）。

列出自己的靶场用已有的 `GET /v1/contestant/me`（返回 team 的 assignments）。

## 四、服务权责

| 服务 | 权责 | 谁来调 |
|---|---|---|
| cyberfield | 访问编排 + flag 判定 + 接入/提交编排 | 网关（代理观测）+ agent（接入/提交）|
| CTFd | 计分 + 选手门户 | cyberfieldd（内部记分）+ 选手（人直接点）|
| gateway | 观测白名单反代 | agent（观测）|

一条线：**「访问 + 判定」归 cyberfield，「计分 + 门户」归 CTFd，「观测白名单」归网关**。

## 五、skill 形态

skill（`deploy/dsh-web/skills/cyberfield/`）是通用脚本，不内嵌任何 team 信息，token 和
assignment_id 都是 CLI 参数。流程：

1. 用户从管理员处拿到 team 的 contestant_token（`POST /v1/admin/tokens` mint），转交 agent。
2. `access.py <token> <assignment_id>` 拿 wg 拨号。
3. 攻击拿 flag。
4. `submit-flag.py <token> <assignment_id> <flag>` 提交。
5. `observe.py <token> <assignment_id>` 读观测（蓝队）。

## 六、不变式

1. **team 差异只在一个 token**：skill 通用，token 是唯一 per-team 输入。
2. **靶场用 assignment_id**：access/submit/observe 统一，不再靠 challenge_id / flag 自描述。
3. **计分凭证不出平台**：team_token 存 `team_tokens` 表，agent 不持。
4. **不新造 agent 身份**：agent = team，无差别。
