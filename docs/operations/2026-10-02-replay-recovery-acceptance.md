# 观测补发与恢复验收

日期：2026-10-02。实现基线：f617e3f 后的本轮变更。设计与语义见 [观测持久投递](../design/observation-delivery.md)。

## 入口

```sh
# 在具备 root、Docker、WireGuard、BTF/eBPF 能力的专用宿主运行
make test SUITE=e2e-observability PYTHON=python3
make test SUITE=e2e-recovery PYTHON=python3
```

两套使用同一平台 Compose 与测试 overlay；CI 在同一 job 内串行执行。`SUITE=all` 同样串行包含核心比赛、观测和恢复，不能同时抢占宿主数据面。

## 观测专项增强

- 原九项观测用例保留。
- Loki 停止时生成真实事件，确认 JSONL 已写入，然后在故障期间重启 obs，排除仅靠内存重试通过的可能。
- Loki 恢复后必须从带权限网关查到故障期的旧 marker；同时验证新事件，原始时间不改成重试时间。
- 新增数据库引用用例：确认 source、相对目录、topology metadata 和唯一行；其他队伍读取该 assignment 引用被拒。

## e2e-recovery 的真实闭环

1. 启动源隔离平台，登录、创建两队单题比赛，通过真实接入解题得 100 分。
2. 产生并确认观测原文、Loki marker、数据库引用；保存身份与成绩摘要，生成一个加密比赛码用于验证旧密文恢复。
3. 归档并核对租约、包、子网和 topology 回收；停止所有写入方，数据库保持运行。
4. 调用实际 `state_migration.backup`，生成两个数据库 dump、Sysbox home、campaigns 和服务身份备份，核对 manifest。篡改副本必须被拒绝。
5. 删除源测试栈，建立新 project；从备份导入两个空数据库，恢复文件的权限和数字 UID/GID。
6. 从备份中的实际容器配置恢复主密钥、WireGuard 身份和控制凭据；两个服务 token 逐字节哈希核对，不能由源 Stack 内存或重新生成的 token 替代。
7. 验证原管理员 session、用户身份、成绩、引用和旧加密比赛码；失效的队伍 session 必须仍被拒绝。
8. 目标 Loki 使用空存储，只在新副本清除发送偏移，验证原始文件重建出的历史 marker 可查询。
9. 在恢复后的平台重新登录、发布建赛、启动环境、接入解题得 100 分，再归档并核对资源回收。

该演练包含观测查询恢复与恢复后的新业务操作，不以 dump 文件存在或校验和通过代替恢复成功。

## 调试中发现的边界

- 当前 Compose 不支持 create --no-deps，目标控制面创建改为 up --no-start --no-deps --build。
- 已归档比赛的队伍 session 按既有授权语义失效；历史读取使用管理员，另断言旧队伍会话继续被拒。
- 恢复用 fixture 持续发送同一无害 marker，直到确认其已进入源存储；恢复测试不把一次短命进程未被采集误判为备份损坏。Tetragon 采集本身由观测专项独立验收。
- tar 的标准 data filter 会去掉属主信息；当前允许已验证的普通文件/目录与内部相对链接，再保留数字 UID/GID。路径逃逸、外部链接和特殊文件拒绝。
- 旧部署未配置新观察身份时仍可备份，manifest 明确记录该身份不存在。

## 结果与边界

- 完整串行验收：**15 passed in 377.79s**，包含观测 10 项、完整恢复 1 项、root 恢复工具检查 4 项。证据：本机 `/tmp/cyberfield-replay-recovery-20261002-fc2ce060`。
- 最终目录持久化与内部链接修正后的定向复验：**9 passed in 237.26s**，包含观测关键链路 3 项、完整恢复 1 项、root 恢复工具检查 5 项，无跳过。证据：`/tmp/cyberfield-replay-recovery-20261002-94e15ed6`。
- Go 全量测试、go vet、obs/HTTP/服务身份 race 检查通过。一次性真实 PostgreSQL 集成通过，覆盖追加迁移、引用幂等、旧 generation 和未来 generation 拒绝。
- Python 模块与 harness 测试：**196 通过、3 跳过**；两项既有显式 opt-in 用例未在默认回归运行，另一项 mixed-UID 测试在非 root 回归跳过，已在上面的 root 实机验收中执行并通过。
- 结束后按实际标签核对：E2E 容器、网络、卷均为 0；Sysbox 动态容器与临时 runner 为 0；cfwg0、选手命名空间无残留。临时报告目录保留，不等于长期证据归档。

适用范围为单机、专属 Sysbox 的维护窗口恢复，且源比赛已归档。不中断业务的热备、VM 内存恢复、活动比赛的跨机接管、外部共享数据库恢复不在本次保证内。恢复包含敏感凭据，目录保持私有，不上传原始备份作为普通 CI 报告。
