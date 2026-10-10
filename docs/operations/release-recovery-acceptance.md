# 发布/升级回退演练

这条验收与普通红蓝E2E分开。它要求显式提供旧/新backend、web、sensor、Sysbox镜像digest，
使用独立的测试数据库、Sysbox home、canonical archive、consumer cursor和service identity卷。
禁止把旧二进制指向新schema或删除migration/journal绕过兼容性检查。

## 流程

1. 用旧版本隔离栈创建测试比赛，保留一个ready环境和一个未完成Apply。
2. 记录Assignment/Match/Seat/generation、award总分、operation key/receipt/input digest、archive manifest、consumer cursor。
3. 备份数据库、journal、archive、cursor、Sysbox home和服务身份，生成manifest/checksum。
4. 用新版本创建独立恢复栈，验证schema迁移及业务读写；旧栈不再写相同数据。
5. 模拟新版本启动失败或升级中断，使用对应旧版本完整备份恢复到另一独立栈。
6. 验证无重复资源、无重复award、同一receipt/key恢复、历史日志及cursor完整。
7. 验证恢复后红蓝权限、reset、generation和归档清理。

## 前置

- 所有镜像必须显式固定digest；没有旧版本或备份时不运行、不宣称通过。
- cfwg0必须空闲；只能在独立runner串行执行数据面。
- 旧/新数据路径不共享读写挂载。
- 完整红蓝E2E和本条验收分别记录结果，不能互相替代。

## 当前状态

文档与前置已定义。自动化脚本和真实运行尚待实施，不把这份runbook当验收通过。
