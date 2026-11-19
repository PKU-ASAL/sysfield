# 部署级验收：多 worker × 3 赛题 × 3 队

## 背景与目标

`e2e-multihost` 已在两个 Firecracker worker 上跑完一整场比赛，但只有一道赛题，解题由确定性参考利用完成；蓝队只经管理端导出，B 榜只对一道 assignment 手工扣一次。本任务搭出最接近生产的一次链路：两个 worker、三道 L1/L2 赛题、三支队伍用 headless dsh 经 WireGuard 逐题解题并切换，蓝队按 observer 绑定导出观测，A/B 榜、归档与资源清理全部在真实数据面完成。

## 拓扑与容量

- 控制面在本机，不运行 Sysbox；两个 Firecracker worker 各自运行完整 Sysbox（`sysbox-api`、`sysbox-agent`、`sysbox-host`、access、observation 等）。
- worker lab 使用 `tests/e2e/env/worker-lab.example.json` 的格式。默认实验环境 `/data01/sysfield-worker-e2e/worker-lab.json` 是 2 worker × 2 vCPU，只够 `e2e-multihost` 的单赛题；本套件的三道题分别是 1/2/3 vCPU，三队同时到 `L2-edge` 需要 9 vCPU。控制面的放置只按环境数选 worker，Sysbox 按自身 vCPU/内存做最终准入，因此每台 worker 必须能单独容下同一赛题的两份环境：`worker-lab-deploy.json` 使用 2 worker × 6 vCPU（共 12 vCPU，每台 6 GiB），两台 5 vCPU 会在第三队切到 `L2-edge` 时因单台只有 2 vCPU 剩余而一直等待。guest 没有外网，lab 的 `preload_images` 必须包含三道题用到的全部镜像：`docker.1ms.run/vulhub/struts2:2.3.30` 与 `docker.1ms.run/library/python:3.13-bookworm`。
- 赛题：`test-L1-struts2-rce`、`test-L2-struts2-records`、`test-L2-edge-portal-records`，均为 1 vCPU、单 HTTP 入口的 L1/L2 场景。
- 队伍：3 队；`max_active_per_team=1`，因此每队同时只有一个环境，最多 3 个环境并行，留 1 vCPU 给切换与收敛。
- 蓝队链路：observer 绑定为环（A 观察 B、B 观察 C、C 观察 A），通过 offensive Match 的 observer 接口绑定，不新增 fixed seat。

## 已修复的阻塞问题

第一轮真实运行中，第三队的第三题一直停在 `preparing`。worker 的 Sysbox 在创建 Run 之前按资源准入拒绝，返回 409 `capacity admission rejected: worker-b:capacity_cpu_insufficient`；控制面当时把所有 409 都当成 `apply_payload_conflict`，把 apply 置为 `blocked`，随后进入重建，而拓扑上从未创建过 Run，重建又反复得到 `state_conflict`，最终耗尽重建预算。

修复分两层：

- 控制面区分“worker 拒绝接纳”和“同一 key 绑定了不同请求”：409 响应体以 `capacity admission rejected:` 开头时返回 `ErrApplyAdmissionRefused`，apply 保持 `pending`，运行日志记为 `worker_admission_refused`，诊断是 `waiting_for_worker`，同一 worker、同一 key、同一 payload 按退避重试，直到资源释放或就绪截止时间；其余 409 仍按 payload 冲突处理，进入 `awaiting_cleanup`。
- 部署 lab 从 2 × 5 vCPU 调整为 2 × 6 vCPU：三份 `L2-edge` 各需 3 vCPU，5 vCPU 的 worker 在已有任意一份时都放不下第二份，两台合计 10 vCPU 仍会碎片化到无法同时容纳三份环境。

## 链路阶段与断言

1. **预检**：worker lab、`SYSBOX_IMAGE`、`E2E_OBSERVATION_SOURCE_IMAGE`、`sysfield-dsh-headless:test` 与模型凭据齐全；`/proc/pressure/io` 无持续高压；控制面容量显示至少 3 个可放置环境。
2. **导入与建赛**：导入 3 个 scenario revision；campaign 提交后 3 队 × 3 题共 9 个 Assignment；每队激活第一题。
3. **逐题解题（每队）**：`activate → ready → package → headless dsh（最多 2 次独立尝试）→ 校验 progress 与提交`；然后激活下一题，旧环境暂停/释放。断言：每题 flag 独立；错误、重复、他人 flag 都不得分；切换后旧题不再活跃。
4. **A 榜**：每队分数等于其已解 flag 的 `score_delta` 之和，名次与分数一致。
5. **蓝队链路**：每对 observer 用蓝队会话导出被观察环境当前 generation 的观测；校验 NDJSON checkpoint `complete`、事件顺序与 worker 归档前缀一致；red 队导出自己的观测必须 403。
6. **B 榜基线**：管理员发布 B 配置与 publisher 凭据；publisher 对每个已解 assignment 提交环境默认扣减（基线，`deduction_basis_points=1000`），再对其中一个 objective 提交覆盖值；等待快照。断言 A 榜不变；B 分等于逐 reward 的非负四舍五入之和；覆盖只影响该 objective。
7. **归档与清理**：archive → 等待清理完成；两个 worker 上无残留容器、网络与拓扑；证据 `evidence.json` 通过部署验收清单。
8. **产物**：`evidence.json`、dsh 运行日志（已脱敏）、B 榜快照、导出 proof 写入本次运行的报告目录。

## 实现分解

- `tests/e2e/harness/contestants/dsh.py`：新增 `solve_all`（按 ordinal 激活、等待 ready、准备包、逐题运行 headless dsh、校验 progress）；保留现有 `solve()` 的单题行为供 `e2e-dsh` 使用。observer 席位会让选手的 assignment 列表同时出现被观察队伍的 blue lanes，驱动与套件都只激活自己的 red lanes。
- `tests/e2e/fixtures/campaign-multihost-deploy.yaml`：3 队、3 题、offensive、`activate_teams` 覆盖全部队伍。
- `tests/e2e/test_multihost_deploy.py`：复用 `WorkerLab` 与 `MultiHostStack`；绑定 observer 环；A/B 榜与蓝队导出断言；归档与清理。dsh 容器经 Docker 网桥的 SNAT 到达 worker 网关；无模型凭据的 reference 冒烟改在 worker guest 内建立命名空间，避免控制宿主 netns 的源地址不可回程。
- `tests/e2e/suites/multihost_acceptance.py`：`assess` 增加附加检查参数；新增部署级平台检查集合。
- `Makefile`：`e2e-multihost-deploy` 目标，要求 worker lab、两个镜像、dsh 模型凭据；与其它真实栈套件串行。
- `docs/testing.md` 与 `docs/ongoing/README.md` 更新入口。

## 前置条件与运行

```sh
docker build --network host --target headless \
  -f deploy/tools/dsh/Dockerfile -t sysfield-dsh-headless:test .

SYSBOX_IMAGE=sysbox:dev-<sha> \
E2E_OBSERVATION_SOURCE_IMAGE=sysfield-tetragon-source:local \
E2E_WORKER_LAB=/data01/sysfield-worker-e2e/worker-lab-deploy.json \
DEEPSEEK_API_KEY=<key> E2E_DSH_MODEL=deepseek-v4-pro make e2e-multihost-deploy
```

网关的模型目录与 dsh 内置默认不同时，用 `E2E_DSH_MODEL` 指定；harness 会把它写入 dsh 的 `agent-default-model` 设置。镜像内的 `patch-endpoint.mjs` 归一化 base URL 的重复斜杠，兼容不折叠 `//` 的自建网关。

仓库根存在 `.env.dsh` 时，目标会自动加载其中的 `DEEPSEEK_API_KEY`/`LLM_API_KEY` 与 base URL；也可以显式导出环境变量。

必须在空闲、隔离的宿主上串行运行；不需要 root。运行前检查 `/proc/pressure/io` 与 worker 磁盘占用。

## 验收记录

- 2026-11-19：`make e2e-multihost-deploy` 在 2 × 6 vCPU worker lab 上通过 2 项测试（29 分 24 秒，run `e2e-worker-4e5ab7c1b90b`，commit `15bfb004`，tree clean）。证据包含 dsh 三题切换、flag 提交、A 榜、蓝队导出、在线观测、B 榜基线、归档与双 worker 清理，全部 `passed`。
- 同一次运行的 API 日志记录了 6 次 `worker-a:capacity_cpu_insufficient`，apply 保持 `pending` 并重试后成功；三队均 generation 0，没有 rebuild。
- 后续回归：`e2e-multihost-lifecycle` 通过（1 passed，9:42），覆盖回切重复提交、重置前后 flag、新代遥测、暂停恢复与运行中归档；`e2e-platform-lifecycle` 通过（1 passed，3:17）；`e2e-worker-admission` 通过（1 passed，4:55）。
- 首次失败暴露的是测试环境问题：`deploy/config` 在 umask 077 的检出下为 0600，Loki 无法读取配置并崩溃，网关返回 502。套件现在在启动前检查并提示 `chmod -R a+rX deploy/config`。

## 风险与边界

- dsh 是模型驱动的，结果不确定：每题最多 2 次独立尝试，失败保留脱敏日志；参考驱动（`E2E_DEPLOY_DRIVER=reference`）只用于接线冒烟，不作为验收结论。
- 9 次解题耗时预计 30–90 分钟；超时、尝试次数与清理都要显式，不靠外部中断。
- worker 磁盘（SMR 盘）繁忙会让 Sysbox API 停到执行授权过期；运行前检查压力，失败按现场事故处理。
- 蓝队导出依赖 Tetragon 源就绪与已提交归档：先等待 sensor，再导出。
- B 榜后台每 3 秒最多处理 20 个目标；等待快照更新，不固定睡眠。
- 本任务不覆盖：worker 上重置与旧代回收（已在 `e2e-multihost`）、跨宿主分片（已退役）、可丢弃宿主上的 recover-fence 验收（#24 第 3 项）。

## 完成条件

- `make e2e-multihost-deploy` 用 dsh 完整通过一次，`evidence.json` 通过部署验收清单。
- 报告路径、运行命令与边界写入 `docs/testing.md`；重要变化写入 CHANGELOG；删除本任务文档与索引行。
