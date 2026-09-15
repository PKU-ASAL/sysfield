> 历史设计：不代表当前运行契约。当前实现见 ../architecture.md 和 ../operations.md。

# 统一认证（OAuth 2.0 / OIDC）+ 准入控制设计

日期：2026-09-13
状态：认证主链路已于 2026-09-14 实施；当前实现与验证见 [uaaa-implementation.md](uaaa-implementation.md)。下文保留原始设计，实际浏览器使用 HttpOnly 会话，不在回调 URL 下发 token。

## 一、背景与目标

选手和管理员都通过学校统一认证（UAAA，OAuth 2.0 / OIDC）用学号登录。在此基础上加一层
**准入控制**：只有「被邀请过 / 参赛过」的学号（白名单）能直接进；从未受邀的学号认证后
需输入**比赛码**才能自助入队参赛。

## 二、技术选型

- 不用 NextAuth（前端是 Vite + React SPA）。
- shadcn 只做登录/表单 UI；OAuth 协议在 Go 后端，用 `golang.org/x/oauth2`。
- 复用现有 `SignContestantToken` 下发 token，OAuth 只是「另一种拿 token 的方式」。

## 三、数据模型

```sql
-- 用户档案 + 角色
CREATE TABLE users (
    student_id    TEXT PRIMARY KEY,      -- 从 profile 提取（key 可配置）
    name          TEXT,                  -- 从 profile 提取（key 可配置）
    email         TEXT,
    role          TEXT NOT NULL DEFAULT 'contestant',  -- contestant / admin / super_admin
    profile       JSONB,                 -- UAAA userinfo 返回的完整 dict（原始，可扩展）
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now(),
    last_login_at TIMESTAMPTZ
);

-- 队伍绑学号（白名单派生源）
ALTER TABLE campaign_teams ADD COLUMN student_id TEXT;
CREATE INDEX campaign_teams_student_idx ON campaign_teams (student_id);

-- 比赛准入码
ALTER TABLE campaigns ADD COLUMN access_code_hash TEXT;
```

关系：`users` 是「人」，`campaign_teams.student_id` 是「人参加了哪些比赛」，
`campaigns.access_code_hash` 是「比赛怎么自助进」。

**白名单 = `campaign_teams.student_id` 派生**（不冗余存）：

```sql
SELECT EXISTS(SELECT 1 FROM campaign_teams WHERE student_id = $1)
```

两条「参赛」路径都写 `student_id`：① 建赛导入学号（受邀）；② 比赛码入队。所以「受邀过」
和「参赛过」统一为「student_id 出现过」，记录累积、永不清理，自然满足「参加过即永久白名单」。

## 四、OAuth 协议流程（授权码 + PKCE）

```
① 前端「统一认证登录」→ GET /auth/oauth/login → 302 到 UAAA /authorize
② UAAA 授权 → 302 回 /auth/oauth/callback?code=xxx
③ 后端：code + client_secret → 换 token → /userinfo → 整包 json
④ 整包存 users.profile(jsonb)，按配置 key 提取 student_id / name / email
⑤ 判定白名单（EXISTS campaign_teams.student_id）
⑥ 按角色 + 白名单分流，发对应 token
```

**字段提取（配置驱动，鲁棒）**：UAAA 返回整包 dict，存 `profile`；`student_id`/`name`/`email`
按 `.env` 里的 key 提取：

```
OAUTH_STUDENT_ID_KEY = student_id   # UAAA 若是 sid/userid，改这里
OAUTH_NAME_KEY       = name
OAUTH_EMAIL_KEY      = email
```

## 五、认证后分流（决策表）

| 学号情况 | 结果 |
|---|---|
| `role` = admin / super_admin | 发 admin token → `/admin`（role 优先，不展示选手身份） |
| 白名单 + 只有 1 场比赛 | 发 contestant token → 直接进选手门户 |
| 白名单 + 多场比赛 | 返回 memberships 列表 → 前端「选比赛」页 |
| 非白名单 | 返回 `need_access_code` → 前端「输比赛码」页 |

## 六、比赛码

- 生成：EFF diceware 词表随机 4 单词，`-` 连接（`panda-river-quick-fox`）。
- 存储：`sha256(code)` 存 `campaigns.access_code_hash`，明文只在生成时给管理员看一次。
- 验证：`POST /auth/oauth/join { access_code }` → sha256 → 遍历匹配哪场比赛 →
  自动建队（`team_id = student_id`，`student_id = student_id`）→ 发 contestant token。

## 七、建赛 + CSV 导入

- 建赛/详情页「参加者」区：学号文本框（多行/逗号）+ **CSV 上传**（`学号[,姓名]`）。
- `POST /v1/campaigns/{id}/teams/import`：解析 CSV → 循环 `AddTeam`（每学号一队，
  `team_id=student_id`）→ 同时 upsert `users`（带姓名则先填 `name`，学号未见也建空档案）。

## 八、管理员（主管理员 + 普通管理员）

- `users.role` 三档：`contestant` / `admin` / `super_admin`。
- **bootstrap**：`.env` 的 `OAUTH_SUPER_ADMIN_STUDENT_ID`，首次该学号登录写 `role=super_admin`。
- **super_admin**：现有 admin 全部能力 + 「管理员管理」（增删 admin）。
- **admin**：完整 admin 能力，唯独不能管管理员名单。

## 九、给 UAAA 管理员的申请清单

| 项 | 值 |
|---|---|
| 应用名 | AgentField |
| `client_id` | `cn.edu.pku.agentfield` |
| `redirect_uri` | `https://agentfield.pku.edu.cn/auth/oauth/callback`（+ 开发 `http://localhost:39888/...`） |
| `grant type` | `authorization_code` + PKCE |
| `scope` | `student_id`（必）、`name`、`email` |

UAAA 回填：`client_secret` + authorize/token/userinfo 三个端点。

cyberfield 侧 `.env`：`OAUTH_CLIENT_ID` / `OAUTH_CLIENT_SECRET` / `OAUTH_AUTHORIZE_URL` /
`OAUTH_TOKEN_URL` / `OAUTH_USERINFO_URL` / `OAUTH_REDIRECT_URL` / `OAUTH_SCOPE` /
`OAUTH_STUDENT_ID_KEY` / `OAUTH_NAME_KEY` / `OAUTH_EMAIL_KEY` / `OAUTH_SUPER_ADMIN_STUDENT_ID`。

## 十、后端端点清单

| 端点 | 作用 | 权限 |
|---|---|---|
| `GET /auth/oauth/login` | 302 到 UAAA authorize | 公开 |
| `GET /auth/oauth/callback` | 换 token → userinfo → 分流 → 302 带 token 回前端 | 公开 |
| `POST /auth/oauth/join` | 输比赛码入队 | 认证态（临时） |
| `POST /v1/campaigns/{id}/teams/import` | CSV 批量建队 | admin |
| `POST /v1/campaigns/{id}/access-code` | 生成/重置比赛码（返回一次明文） | admin |
| `GET/POST/DELETE /v1/admin/members` | 管理员名单管理 | super_admin |

## 十一、与现有代码的衔接

1. **复用 `AddTeam`**：CSV 导入和比赛码入队都走现有 `buildcampaign.AddTeam`（派生
   assignment + canary + 活跃度），只是 team_id/student_id 来源不同。
2. **复用 `SignContestantToken`**：OAuth 后发 token 不新造。
3. **复用活跃切换**：比赛码入队的新 assignment 自动套「初始只活跃第一道」。
4. **`users` 表是新的**：OAuth 回调、CSV 导入、admin 管理都要碰它。

## 十二、落地顺序

1. 数据模型迁移 `010`：`users` + `campaign_teams.student_id` + `campaigns.access_code_hash`。
2. 建赛 + CSV 导入（学号绑定 + 批量建队）。
3. 比赛码（生成 + hash 验证 + join 端点）。
4. OAuth 接入（authorize/callback，先接假 userinfo 跑通）。
5. 认证后分流前端（白名单直接进 / 选比赛 / 输码）。
6. 管理员名单管理 + 对接真 UAAA。
