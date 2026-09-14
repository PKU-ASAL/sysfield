# 比赛码、到期归档与选手接入文件

2026-09-14。

## 比赛码

管理员 GET /v1/campaigns/{id}/access-code 持续读取。POST 同一路径只在没有比赛码时创建，重复请求复用；POST /access-code/reset 明确替换，旧码失效，已加入的名单不变。比赛码可以多人使用，不按加入次数消耗；各用户仍须学校认证，并受比赛截止时间和队伍人数限制。

数据库保留 hash 用于验证，并用主密钥派生的 AES-GCM 密钥加密保存可显示内容，campaign ID 作为 AAD。明文只由管理员认证接口返回，Cache-Control: no-store。旧版只有 hash 的记录不可恢复，页面提示需要明确重置一次；迁移不会自动使旧码失效。

## 到期

独立后台任务启动即检查，之后每个 reconcile interval（默认 5 秒）查询截止时间已到的 committed/open/closed 比赛，交给 lifecycle 服务复核并以 CAS 归档。已归档不重复更新。环境清理由已有归档 reconcile 执行，名单、成绩、事件保留。列表和比赛上下文每 15 秒刷新。部署后也会处理已经过期的历史比赛。

## 文件

鉴权 POST provision 准备、GET package 只读下载 在比赛有效窗口且题目活跃时签发一次 profile，并返回三个可下载内容：wg0.conf、AGENTS.md，以及包含这两个文件的 ZIP。菜单提供三个选项。ZIP 中的 profile 与本次返回完全一致。

AGENTS.md 包含对应披露级别的任务（缺失时兼容旧 task，再退 description）、比赛/队伍/版本身份、WireGuard 接入说明。不包含更高档位任务、CTFd captain token 或 flag 答案。不是额外的通用代理能力插件。

## 验证

HTTP 测试覆盖加密读取、重复生成/明确重置、管理员隔离、跨比赛密文不可解密，ZIP 文件名/内容一致、低档位不泄露高档位。独立 PostgreSQL 集成验证到期归档、重复执行幂等及持久存储。浏览器验证刷新后比赛码可见与三种下载文件名。
