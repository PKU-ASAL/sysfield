# 统一认证（OAuth 2.0 / OIDC）接入设计

日期：2026-09-13
状态：待评审 / 待实施

## 一、背景与目标

选手和管理员都通过学校统一认证（OAuth 2.0 / OIDC）登录：用学号在认证服务侧
授权，cyberfield 拿到学号后映射到队伍或管理员身份。认证服务管理员只需配置
`client_id`（反向域名风格）、回调 URL 和 scope（学号），cyberfield 侧 `.env`
填好即接入，不改代码。

## 二、技术选型

- **不用 NextAuth**：前端是 Vite + React SPA，NextAuth 面向 Next.js。
- **shadcn 只做 UI**：登录按钮、回调页、选比赛页、管理员管理页的表单。
- **协议在 Go 后端**：`golang.org/x/oauth2` 跑授权码流程，复用现有
  `SignContestantToken` 下发 token。

## 三、OAuth 协议流程（授权码 + PKCE）

```
选手/管理员点「统一认证登录」
  → 302 认证服务 /authorize?client_id&redirect_uri&scope=student_id&state&code_challenge
  → 用户在认证服务用学号登录并授权
  → 302 回 cyberfield /auth/oauth/callback?code&state
  → cyberfield 后端：code + code_verifier 换 token（client_secret）
  → 用 token 调 /userinfo → { student_id, name? }
  → 按学号分流（见下）→ 发 token → 302 回前端带 token
```

优先 OIDC（标准 `/userinfo`）；纯 OAuth 时退化为自定义 userinfo 端点，其余不变。

## 四、身份模型：统一登录 + 按学号分流

一个「统一认证登录」入口，回调拿到 `student_id` 后由后端分流：

```
student_id
  ├─ 在 admin_members 名单？ → 发 admin token → 进 /admin
  └─ 否则 → 查 (campaign, student_id) 的 team → 发 contestant token → 进选手门户
```

原 `admin/admin` 用户名密码保留，作为 bootstrap 与兜底。

## 五、数据模型

```sql
-- 方案 B：队伍绑学号
ALTER TABLE campaign_teams ADD COLUMN student_id TEXT;
CREATE INDEX campaign_teams_student_idx ON campaign_teams (student_id);

-- 管理员学号名单
CREATE TABLE admin_members (
    student_id TEXT PRIMARY KEY,
    is_super   BOOLEAN NOT NULL DEFAULT FALSE,  -- 主管理员 = TRUE
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
```

**主管理员 bootstrap**：`.env` 的 `OAUTH_SUPER_ADMIN_STUDENT_ID`，首次启动 / 首次
该学号 OAuth 登录时自动写入 `admin_members(is_super=TRUE)`。

## 六、学号 → team（方案 B）

`campaign_teams.student_id` 在 admin 加队时填（详情页「新建队伍」加学号输入，或
批量导入学号名单）。OAuth 登录后：

```
查 campaign_teams WHERE student_id = :学号
  ├─ 0 条 → 「未绑定任何队伍」，提示联系管理员
  ├─ 1 条 → 直接 SignContestantToken(campaign, team)
  └─ N 条 → 登录后弹「选比赛/队伍」页；之后可在选手门户顶部切换
```

## 七、主管理员与权限

- **主管理员（is_super）** = 现有 admin 全部能力 + 额外的「管理员管理」（增删
  管理员学号）。
- **普通管理员（非 super）** = 完整 admin 能力，但不能管理管理员学号。

## 八、给认证服务管理员的配置

| 项 | 值 |
|---|---|
| `client_id` | `cn.edu.pku.cyberfield` |
| `client_secret` | 随机生成 |
| `redirect_uri` | `https://<域名>/auth/oauth/callback` + `http://localhost:39888/auth/oauth/callback` |
| `scope` | `student_id`（必）、`name` / `email`（可选） |

cyberfield 侧 `.env`：`OAUTH_CLIENT_ID` / `OAUTH_CLIENT_SECRET` /
`OAUTH_AUTHORIZE_URL` / `OAUTH_TOKEN_URL` / `OAUTH_USERINFO_URL` / `OAUTH_SCOPE` /
`OAUTH_REDIRECT_URL` / `OAUTH_SUPER_ADMIN_STUDENT_ID`。

## 九、改动清单

**后端（cyberfieldd）**
1. OAuth 配置加载 + `GET /auth/oauth/login`（302 authorize）+ `GET /auth/oauth/callback`（换 token → userinfo → 分流 → 发 token → 302）。
2. `admin_members` 表 + 增删查（写操作仅 is_super）。
3. `campaign_teams.student_id`：加队填学号 + 按学号查。
4. `GET/POST/DELETE /v1/admin/members`（主管理员管理管理员学号）。

**前端（web）**
1. 登录页「统一认证登录」按钮 + 回调页（取 token → localStorage → 按角色进 /admin 或 /）。
2. 选手端「选比赛/队伍」页（多队时）+ 顶部切换。
3. admin 端「管理员管理」页（主管理员可见）。

## 十、落地顺序

1. 后端 OAuth 端点 + `admin_members`/`student_id` 迁移（先接假 userinfo 验证闭环）。
2. 前端「统一认证登录」+ 回调 + 分流。
3. 加队填学号 + 选手「选比赛」。
4. admin「管理员管理」页 + 主管理员 bootstrap。
5. 对接真实认证服务（管理员配 client_id/redirect/scope）。
