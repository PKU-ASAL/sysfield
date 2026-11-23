# worker 容量与放置：个数均衡不等于资源够用

状态：风险已记录，E2E 已加固，生产配置待运维处理。放置规则见 [多 worker 运行](../distributed-runtime.md#环境如何分配到-worker)，
这里只记风险、证据和处理建议。

## 风险

控制面按“活跃环境个数最少”选 worker（个数相同按名字），一个拓扑放置后**永不更换**；worker 的 Sysbox 却按**自己的
CPU 和内存**准入。两者度量不同：个数均衡时，较重的赛题仍可能集中在一台 worker 上。那台 worker 拒绝最后一个环境
（`capacity admission rejected: <worker>:capacity_cpu_insufficient`，错误类别 `worker_admission_refused`）后，控制面按设计
不换 worker，只对同一请求退避重试，直到那台 worker 释放 CPU。如果释放要等其他环境结束，这个环境就一直等不到。

表现：该队的环境一直 `creating`，运行日志里 apply 反复 `worker_admission_refused`；另一台 worker 可能是空的。

## 证据

2026-11-22 真实栈 `e2e-multihost-detection`（两台 6 vCPU/6 GiB 的 worker，三队并发）失败：

- 三个队的第三道题 `L2-legacy-portal` 都被放到 `worker-a`（按日志首次出现时间重建，放置时刻的计数没有直接观测），
  第三个环境被拒绝 35 次（每分钟一次，同一幂等键），约 30 分钟后超时；`worker-b` 上只有较轻的前两道题。
- E2E harness 登记 worker 时没有设置 `capacity`，所以“按个数限流”这一层没有起作用。
- 之前通过过的运行没有保存放置记录，无法解释为什么那次没有集中；最可能是时序不同。

## 生产现状（2026-11-22，1120 联测，只读核对）

- `SYSFIELD_SYSBOX_WORKERS_JSON` 里 `worker-01`、`worker-02` **都只有 `token`，没有 `capacity`，也没有 `cordoned`**。
- 当前活跃环境个数 5 和 4，历史放置 68 和 65，分布均衡；`assignment_runtime_operations` 里没有 `worker_admission_refused`
  记录。目前同时运行的环境不多，风险没有发生，但结构上和 E2E 失败时相同。

## 运维建议（生产）

1. **给每台 worker 设置 `capacity`。** 取值 = 这台 worker 在最重的赛题组合下能同时准入的环境数：用 worker 的 vCPU、内存
   除以最重赛题的占用（Sysbox 拒绝日志里的 CPU/内存数字可作依据），再留余量。超过上限时控制面不选这台，也不记录放置，
   环境以 `placement_unavailable` 等待，空位出现后放到另一台，不会被定死在一台已满的 worker 上。保守起步，观察后再调。
   - 改的是控制面 `match.env` 里的 `SYSFIELD_SYSBOX_WORKERS_JSON`（加 `"capacity": N`），需要重启 `api`，按
     `--no-deps api` 并先 `--dry-run`，选在没有环境正在创建的时刻（现有提交和创建闸门的检查方法同 reader 升级）。
   - 已有放置不变；若 `capacity` 小于当前活跃个数，只是暂时不再放新环境。
2. **加告警。** apply 处于 `worker_admission_refused` 超过 5 分钟就告警。可用的只读查询：
   ```sql
   SELECT o.topology, o.status, o.error_class, o.attempts, now() - o.updated_at AS since_update
   FROM assignment_runtime_operations o
   WHERE o.intent = 'apply' AND o.error_class = 'worker_admission_refused'
     AND o.status NOT IN ('succeeded', 'handed_off');
   ```
   同时观察每台 worker 的活跃个数（`runtime_placements` 联最新操作，口径同控制面的 `liveLoad`）。
3. **环境已经被堵住时（应急）。**
   - 看 `GET /v1/assignments/{id}/runtime` 和上面的查询，确认是准入拒绝，而不是别的失败。
   - 让满载 worker 上空闲的环境释放（队伍切换赛题、管理员暂停或归档），腾出 CPU 后同一请求会被自动接纳。
   - 在配置了 `capacity` 的前提下，对被堵住的 Assignment 做 reset：新一代的“优先留在原 worker”只在原 worker 还能接纳时成立，
     满了就会选另一台。**这一条没有在真实栈验证，应急前先在测试环境确认。**
   - 不要手工改 `runtime_placements`：放置是只写一次的权威记录。
4. **容量规划。** 新增赛题要在两台 worker 上各实测一个环境的 CPU/内存，再回写 `capacity`；赛题变重时重新核对。

## 代码方向（未决，需要设计）

放置按个数、准入按资源，是度量不一致。可选方向：按赛题占用加权放置；或允许在“Sysbox 尚未接受任何 Run”之前，因准入拒绝而
有限次重选 worker（现有的不变式是放置只写一次，需要先论证这样不会破坏释放证明和 Run 的归属）。本页不做决定。

## 已做

- E2E harness 的 `worker_capacity` 参数（默认 0，保持“只由 worker 自己准入”，`e2e-worker-admission` 依赖这一点）；部署和检测
  套件使用的共享 fixture 默认设为每台 2 个，可用 `E2E_WORKER_CAPACITY` 覆盖。

## 完成条件

生产 `capacity` 已配置并有告警；在真实栈上对“个数均衡但资源不均”的场景有回归（本页第 1 条的 E2E 重跑结果记在 PR）；
代码方向有结论。
