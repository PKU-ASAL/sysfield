# 架构清理实施记录

用户批准的顺序：基线提交 → 删除旧页面 → OAuth-only → 统一生命周期 → HTTP 端口拆分 → 接入包生成/下载分离 → 仓储收敛 → bundle/文档/测试。

- [x] 创建可回滚基线提交，忽略生成的浏览器产物。
- [x] 删除旧 views 页面及 token UI。剩余业务页面迁入 features。
- [x] 删除浏览器密码/bearer 用户认证与签发；遥测网关同样只接受 OAuth session；CTFd 内部凭证保留。
- [x] lifecycle.Service 统一手动/自动状态推进，CAS 输家重读，不误报成功。
- [x] httpapi.Dependencies 具名注入 CampaignReader、AssignmentReader、ParticipantStore、AccessCodeStore 等功能端口。
- [x] provision.Service + migration013，将生成与只读获取分离；加密缓存按版本/截止/撤销失效。
- [x] 合并 CampaignStore/CampaignStateStore 与 Reader 对应方法到 CampaignRepository，环境到 AssignmentRepository，身份到 IdentityRepository。
- [x] 路由懒加载、production preview 测试、按功能拆分浏览器测试、现行架构/运维文档、历史文档归档。

当前进程内操作协调限定单控制面实例；这不是分布式锁。CI 的 PostgreSQL 测试必须使用测试库。变更不包含未经用户确认的比赛状态操作或再次清空数据。

验证：Go 全量、go vet、lifecycle/provision/httpapi race 测试、独立 PostgreSQL 全量集成均通过。38 项浏览器全量通过，新增请求顺序用例后 package 定向 5 项通过；7 项 Python 场景测试通过。主入口 JavaScript 从约 571 kB 降至约 427 kB，管理和选手路由分包。

最终只读评审修复了接入撤销缓存失效、生成失败补偿，以及网关 event_type LogQL 注入。
