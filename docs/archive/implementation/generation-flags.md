# 逐代 flag 测试切换

新版本以 assignment、generation、objective key 派生 flag，重启和同代重试不改变值。
reset 或自动重建切代事务提交后旧值立即无效，无宽限期；已经发放的分数保留。
有效新值重复提交返回 already_solved，score_delta=0；旧值返回 incorrect。
审计记录提交所校验的 generation，管理 verify-flag 也只匹配当前代。

## 清洁切换

本轮是测试重构，不支持在含旧 flag 或任何旧 Apply journal 的数据库上直接升级。
009 检查到这些记录时中止并回滚，不删除原数据，不保留旧派生器。
使用原版本让已识别的旧实例完成撤销和资源清理；保留必要离线证据，再以新数据库、
新凭据和独立标记的测试栈创建比赛。保留赛题 bundle，通过原有 Sysbox 发布流程登记。
不能删除旧 journal 或 migration 记录绕过检查，也不能把新二进制直接接到旧状态。

新模型仍使用持久 journal；前代 Apply 的恢复必须复现前代 payload，不受当前代变化影响。
同一 master key 同时配置给创建、轮换、Apply 和评分，密钥不得在中途更换。

## 验证范围

数据库回归覆盖 reset/自动 rebuild、旧值失效、新值防重、CAS 失败、实例冲突回滚、
无密钥拒绝、submit/reset 两种强制锁交错、旧 schema 拒绝及回滚。
恢复单测覆盖 Assignment 已到 G2、journal 仍为 G1 时复现 G1 flag。
VM E2E 脚本已改为断言逐代不同值及新凭据下旧值拒绝，但真实 Docker/VM 联合验收
必须在后续隔离测试栈执行，单元/数据库验证不替代数据面证据。
