# API 身份与授权

CyberField 自己保存用户 UUID、角色、比赛成员、定稿席位和凭据。UAAA OIDC 只证明外部身份；本地模式验证已持久化的管理员密码哈希。学号、邮箱和前端页面状态都不授予资源权限。正式路由与请求体见 [OpenAPI](../../../services/match/api/cyberfield.v1.yaml)。

## 请求边界

- 浏览器使用 HttpOnly session。写请求要求精确匹配配置的 Origin 和 CSRF；OIDC 与本地管理员模式不自动合并身份。
- 所有 `/v1` 请求先鉴权，未知路由也不匿名绕过。显式 Authorization 无效时直接拒绝，不回退使用 cookie。
- 队伍登录 token `cf_team_` 可在有效期内复用，每次换取新的队伍 session；它不是 API Bearer。轮换 token 不踢出既有 session，需单独撤销 session。
- Agent opaque token `cf_` 原文只显示一次，仅用于明确允许的 assignment 操作，受 scope、当前成员关系、generation、比赛窗口和撤销状态约束。浏览器 logout 不自动撤销独立 Agent token。
- 内部采样器的部署身份由 API 写入专用持久卷，消费者只读挂载，不使用管理员或选手 token。网关和 API 共用鉴权实现。

## 比赛权限

资源身份从定稿 Match/Seat 读取。红席可获得攻击接入、提交当前 generation flag、按策略申请 reset；红席不能读蓝席观测。蓝席可查询或导出本 Match 被授权 generation 的观测，不得提交 flag、切换环境、取得管理包或改变资源。`adversarial` 的蓝席仍不具备防守写操作。管理员能力由数据库角色重新核验，不信任请求体携带的 role。

受理 reset 不等于重建完成；重置或切题先使旧 package 与接入授权失效。已撤销 peer 必须由数据面确认注销，地址才可再次分配。归档和过期使新业务请求失效，但后台清理仍继续。计分在同一事务内绑定 Match、Assignment、Campaign、红席和收分队伍；调用者不能选择收分方。

## 凭据操作

浏览器在当前 assignment 创建 Agent 凭据，默认 `flag:submit` scope；其他 scope 只能在当前席位允许的范围内申请。服务端生成随机凭据，仅存哈希，响应不缓存；列表只返回元数据，可显式撤销。有效期不超过比赛关闭时间。token 的前缀只辅助选择验证器，不决定授权结果。

真实 live E2E 使用单独的 `e2e:run` 服务凭据，只能管理 `e2e-` 比赛；赛题发布还需 `scenario:publish`。凭据文件权限为 `0600`，明确指定测试目标和受保护的文件路径，不拿浏览器 cookie 冒充 Agent token。

提交、观测、导出和管理请求分别检查席位能力与目标身份；每个导出 chunk 重新授权。前端红蓝页面分开显示操作，但后端仍对每次请求执行同样的检查。验证需覆盖跨队、跨比赛、旧 generation、失败读取及凭据撤销；浏览器测试不能代替真实网络与数据面隔离测试。
