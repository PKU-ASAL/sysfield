# Makefile 与应用部署实施计划

**目标：** 简化运维入口并部署最新前后端与 OAuth 网关。
**实现：** Makefile 直接使用固定项目名的 Compose，复用现有比赛脚本。常规 deploy 只更新应用，不触及数据库、WireGuard 和沙箱容器。

- [x] 修改 Makefile：默认 help，增加 config-check/status/logs/restart/health/backup-db，区分 up 与 deploy，移除含糊的删卷 clean。
- [x] 更新 docs/operations.md：记录命令、服务范围、备份限制与首次安装方式。
- [x] 执行 make help、make -n deploy、make config-check；构建应用镜像。
- [x] 备份平台数据库，将无 Compose 标签的前端容器迁入 cyberfield 项目，然后执行 make deploy。
- [x] 验证健康、OAuth 未登录响应、旧 API 已删除、迁移 013 已应用和前端静态资源可访问，提交更改。
