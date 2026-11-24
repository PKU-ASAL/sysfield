---
title: 管理 worker
description: 在数据库登记表里增加、停放、限量与退役 worker，以及旧实例迁移。
---

# 管理 worker

放置与登记的规则见[worker 与环境放置](../concepts/workers-and-placement.md)；一台新 worker 从零开始的部署见[分布式部署](../get-started/distributed.md)。

## 登记保存在数据库里（迁移 042）

**新部署**设 `SYSFIELD_WORKER_REGISTRY=database`：数据库里的登记是唯一来源，控制面以“没有 worker”的状态启动，每台 worker 都用 `worker add` 加入，不需要四个环境变量，也不需要重启服务。

```sh
./sysfield worker add --from worker.join.json --admin <已批准管理员>   # 第一台和以后每一台都一样
./sysfield worker list --admin <管理员>             # 不显示令牌
./sysfield worker cordon worker-02 --admin <管理员> --reason "更换磁盘"
./sysfield worker uncordon worker-02 --admin <管理员> --reason "磁盘已换"
./sysfield worker capacity worker-02 4 --admin <管理员> --reason "按实测容量"   # 0 表示只由 worker 自己准入
./sysfield worker retire worker-02 --admin <管理员> --reason "机器下线" [--carry-residue]
```

数据库模式下 `--admin` 必填（改动记在这位管理员名下）；`cordon`、`uncordon`、`capacity`、`retire` 另需 `--reason`，随改动保存。`worker add` 不需要 `--reason`。

- **空车队**：没有任何可服务的 worker 时（一个都没登记，或只有 `pending`），`api` 与 `gateway` 照常启动：不创建环境，放置得到“没有可用 worker”，队伍的环境保持等待，第一台 worker 激活后几秒内自动放置。接入网关映射、子网库存、Sysbox 清单、观测读端此时都是空的，由同一个按 epoch 刷新的机制填入。数据库表尚不可读（`api` 还没迁移）时 `gateway` 按空集从 epoch 0 开始跟随。
- **旧实例迁移**：靠四个环境变量登记 worker、没有设这个开关的实例，用 `./sysfield worker import --admin <已批准管理员>` 一次性迁移：在 api 镜像里运行，读取它当前的四个变量，先核对观测链接数、再逐项核对后写入；之后重建一次 `api` 和 `gateway`，并从环境文件里删除那四个变量（以及旧的 `worker add` 写的受管区块）。`import` 只是迁移工具，生产实例迁完之后会删除它。

- **指定环境重置到哪台 worker、确认失联 worker 上的残留**不在本页：前者见[资源不足](../runbooks/resource-shortage.md)，后者见[卡住的环境](../runbooks/stuck-environments.md)。退役时 `--carry-residue` 与它们的关系见下面“状态”一条。
- **未启用数据库登记时**：`worker add/cordon/uncordon/capacity` 改的是 `<数据根>/workers.json` 和环境文件里的受管区块（`worker adopt` 把手写的四个变量收进去，`--dry-run` 只预览），改完要重建 `api` 与 `gateway`；`retire` 在此模式下不可用，需先 `worker import`。
- **改动对运行中的服务生效**：`api` 与 `gateway` 每 5 秒比较一次登记的版本号（epoch），有变化就按同一份快照重建 Sysbox 清单、接入网关映射、子网库存和 `gateway` 的观测读端；正在进行的操作用旧的客户端做完。新增的 worker 会先探测，不应答就整体拒绝，旧的继续运行。
- **令牌加密存库**：一个 AES-256-GCM 密文，密钥由 `SYSFIELD_MASTER_KEY` 派生，worker 名作为附加认证数据（密文不能搬到别的行）。读不开（主密钥与数据库不匹配）时 `api` 与 `gateway` 拒绝启动，不会退回旧变量。**主密钥轮换会使这些密文失效**，轮换流程要包含重新登记令牌；数据库备份与主密钥必须分开保管。
- **状态**：`pending`（已登记，不放环境、不读）、`active`、`cordoned`（保留已有环境，不再放新的）、`retired`（终态，永不删除、不能同名重新登记）。退役只能从 `cordoned` 进行，用 `worker retire`：同一事务内持有放置锁，检查这台 worker 上没有尚无释放证明的拓扑（口径同放置的 `liveLoad`）、没有未注销的接入租约；有阻塞项就拒绝，没有“强制”。已确认残留的世代只有在加 `--carry-residue` 时才被放过，记录里写明“带残留退役”，且仍保持“未解决”，只有 worker 自己的释放证据才能解决。每次改动保存操作者、原因和时间，数据库里禁止删除和改名。
- **迁移导入是一次性的、必须精确**：渲染回去的结果与原变量逐项不一致就拒绝，已有 worker 时拒绝，不合并。数据库有 worker 时仍设置的旧变量会被忽略并在日志里提示。
- **新增 worker 不再需要重建任何服务**：

  ```sh
  ./sysfield worker add --from worker.join.json --admin <管理员> [--scenarios <赛题目录>]...
  ```

  命令依次做：探测这台 worker → 登记为 `pending`（不接收环境、不被读取）→ 取出仍可能创建环境的 draft/committed/open 比赛用到的赛题 revision → 把它们发布到这台 worker 并逐个核对 → 才切 `active`。`api` 与 `gateway` 随后几秒内开始使用它，新 worker 先过能力探测，不应答则被拒绝、旧的继续运行。
  - **赛题从哪来**：控制面只记 revision 的 id 和运行时应返回的 revision，**不保存 bundle 文件**，worker 的 Sysbox 也不能回读，所以要给出赛题目录（缺省 `campaigns/scenarios/prod` 与 `test`，必须与建赛时导入的是同一版本）。每个 revision 做两次核对：bundle 的摘要必须等于平台记录的 revision id；worker 返回的运行时 revision 必须等于平台记录的那个。**任何一个对不上，整批停止，worker 保持 `pending`**，不会激活一台缺赛题的 worker。已关闭、已归档比赛的 revision 不回填。
  - 可重复运行：已经 `pending` 的同名 worker 会继续（发布是幂等的），已经在服务的则拒绝。join 文件在 CLI 所在主机读取，经标准输入送进一次性 api 容器（`--from -` 也可从标准输入读，如 `ssh worker cat worker.join.json | ./sysfield worker add --from -`），令牌不出现在命令行、环境变量或输出里；`--no-probe` 跳过可达性探测。
  - 二进制文件：运行时的发布接口只收文本，bundle 的 `sysbox/` 下有非 UTF-8 文件时报错。
