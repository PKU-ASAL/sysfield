# 给 sysbox 的缺口同步：firewall / locals / provisioner file / rebuild 竞态

日期：2026-09-07
状态：待评审（同步给 sysbox-project）
前置：`docs/design/scenario-authoring.md`（赛题 = 标准 sysbox project + 比赛元数据）

本文是 cyberfield 在接入 sysbox、用 `sysbox/field.sysbox.hcl` 出多节点赛题（L1/L2/L3）时遇到的 4 个 sysbox 侧问题。它们不是 cyberfield 的设计缺陷，而是 sysbox 当前实现与「多节点 + 网络分段 + 装配脚本」这一赛题形态之间的差距。每个问题按「现象 → 根因 → 建议」给出，并附 cyberfield 侧已采用的绕过方式。

> 原则不变：cyberfield 只通过 sysbox 公开 API/HCL 消费，不 hack sysbox 内部。下面这些绕过都是**在 HCL 层绕开**，没有侵入 sysbox 代码——但它们让赛题丢失了部分能力（网络分段、可读装配脚本），值得 sysbox 修。

## 一、`sysbox_firewall` 应用失败（阻断网络分段）

**现象**：带 `resource "sysbox_firewall"` 的拓扑，apply 在 firewall 资源上失败：

```
create sysbox_firewall.records_input: firewall records_input: driver docker:
  apply ruleset: open container network namespace:
  open /proc/3184599/ns/net: no such file or directory
```

**根因**：`pkg/provider/docker/policy.go` 的 `withContainerNetNS` 用 `os.Open(fmt.Sprintf("/proc/%d/ns/net", container.State.Pid))` 进入目标容器 netns 下 nftables 规则。但 `deploy/docker/compose.agent.yml` 里的 `sysbox-agent` 没配 `pid: host`（`PidMode` 为空、`Privileged=false`、`CapAdd=[]`），agent 跑在**自己的 PID namespace** 里，看不到宿主机上目标容器的 PID，`/proc/<pid>` 不存在 → ENOENT。

实测证据：`docker inspect sysbox-agent` 显示 `PidMode=`（空）；`docker exec sysbox-agent ls /proc/<容器宿主机PID>/ns/net` 返回 `No such file or directory`。

**建议**：给 `sysbox-agent` 加 `pid: host`，并授 `NET_ADMIN` + `SYS_ADMIN`（`setns` 进目标 netns + 操作 nftables 需要），例如：

```yaml
  sysbox-agent:
    pid: host
    cap_add:
      - NET_ADMIN
      - SYS_ADMIN
```

**cyberfield 侧绕过**：L2/L3 暂把 `sysbox_firewall` 从 HCL 移除，「内部服务」的分段语义改由题面文字描述承载；L3 的 records 接口另加**应用层 Bearer 认证**（不依赖防火墙）兜底。等 firewall 修好后，把 HCL 里标了「网络分段（待启用）」的注释段恢复成 `resource "sysbox_firewall"` 即可。

## 二、`locals` 块不能引用 `var.*` / `local.*`

**现象**：如下 HCL 在 `locals` 块里引用变量即报错：

```hcl
variable "team_index" { type = number }

locals {
  subnet = cidrsubnet("10.200.0.0/16", 8, var.team_index)   # ← 报错
  web_ip = cidrhost(local.subnet, 10)                        # ← 报错
}
```

```
field.sysbox.hcl:21:47: error: Variables not allowed: Variables may not be used here.
field.sysbox.hcl:22:25: error: Variables not allowed: Variables may not be used here.
```

**根因**：sysbox 的 HCL 求值器不允许在 `locals` 块里引用 `var.*` / `local.*`。字面量的 `locals`（`examples/three-nodes/field.sysbox.hcl` 里全是 `"10.0.1.0/24"` 这种字面量）能用，但一旦引用变量就被拒。

**建议**：让 `locals` 块具备标准 Terraform 语义——`locals` 里可以引用 `var.*` 和（先声明的）`local.*`。这是赛题参数化（`team_index` → 每队 CIDR）的自然写法，否则作者只能把 `cidrhost(cidrsubnet(...))` 到处内联，噪声很大。

**cyberfield 侧绕过**：L2/L3 全程内联 `cidrhost(cidrsubnet("10.200.0.0/16", 8, var.team_index), N)`（与 L1 同款），可读性下降但可工作。

## 三、`provisioner "file"` 的相对 `source` 不解析

**现象**：`provisioner "file" { source = "files/edge-gateway.py" }` 执行后，容器内目标文件不存在（目标目录是空的），依赖该文件的 `provisioner "exec"`（`background = true` 起服务）随之起不来。

**根因**：revision **确实**把整个目录树物化到了 workspace（实测 `/var/lib/sysbox/workspaces/<topology>/files/edge-gateway.py` 存在），但 `pkg/provider/docker/exec.go` 的 `CopyToNode` 是 `os.ReadFile(srcPath)`，`srcPath` 是相对路径，而 apply 前 agent **没有 `chdir` 到该 workspace**（`pkg/runtime/resource_node.go` 的 `runProvisioners` 只做 `expandTilde(p.Source)` 就直接 `conn.CopyFile`）。于是相对 `files/xxx` 落在 agent 的 CWD（不是 workspace）下，读不到。

**建议**：`provisioner "file"` 的相对 `source` 应相对**当前拓扑 workspace 目录**解析（在 `runProvisioners` 里 `chdir` 到 workspace，或把 `source` 与 workspace 绝对路径 join）。这正是 `docs/design/revision-directory-tree-addressing.md` 已经预见的「物化整个目录树」前提，只是解析这一环还没接上。

**cyberfield 侧绕过**：L3 的两个 python 脚本（`edge-gateway.py`、`records-api.py`）改用 **base64 内联**写入（`echo '<base64>' | base64 -d > path`），可读源码仍保留在 `sysbox/files/` 下作参考。代价是 HCL 里内联了大段 base64、可读性差。

## 四、rebuild 的异步 destroy 竞态：`Pool overlaps`

**现象**：一个 assignment 首次 apply（g0）失败触发 rebuild 后，后续代次（g1、g2）在创建网络时报：

```
create sysbox_network.lab: create nat network lab: create docker bridge network
  sysbox-nat-lab-cf-<...>-g2-net-lab:
  Error response from daemon: invalid pool request: Pool overlaps with other one on this address space
```

**根因**：rebuild = `destroy(current)` → `CommitRebuild(generation+1)` → `apply(next)`。`destroy` 是**异步**的（只发 destroy run、不等资源回收），而同一 assignment 各代次的网络 CIDR 相同（`team_index` 由 assignment 确定性派生、跨代不变），网络名却含 `-g<N>`。于是 apply 新代次时，旧代次的 docker 网络还没删，同 CIDR 冲突 → `Pool overlaps`。

**建议**：`destroy` 至少对「网络」这类独占地址空间的资源，在返回前**同步回收**（或 apply 前先清掉同 topology 的残留网络）。否则任何「首轮 apply 失败 + 需要 rebuild」的 assignment 都会被这个竞态卡死，永远收敛不了。

**cyberfield 侧绕过**：保证赛题首轮（g0）就能收敛，避免触发 rebuild。但这只是绕开，不是修复——rebuild 是 cyberfield 的 reset/归档兜底路径，竞态会让它不可靠。

## 五、汇总与优先级

| # | 问题 | 影响 | 优先级 |
|---|---|---|---|
| 1 | `sysbox_firewall` 应用失败（agent 缺 `pid: host`） | 网络分段整个不可用 | 高（赛题「多层隔离」依赖它） |
| 2 | `locals` 不能引用变量 | 参数化拓扑写法啰嗦、易错 | 中 |
| 3 | `provisioner "file"` 相对 source 不解析 | 装配脚本只能内联 base64 | 中 |
| 4 | rebuild 异步 destroy 竞态 | reset/归档兜底路径不可靠 | 高 |

其中 #1 和 #4 是「正确性」问题（会直接让拓扑失败或卡死），#2/#3 是「作者体验」问题（能绕开，但让 HCL 变丑）。建议先修 #1、#4。

## 六、修复后的剩余遗漏（L3 十五节点联调新发现）

sysbox PR #23 已修复上面 #1~#4（pid:host + NET_ADMIN/SYS_ADMIN、locals、provisioner file、plain destroy 同步）。但 cyberfield 用 **15 节点 L3 赛题**（含 mysql/postgres/mongo/jenkins/grafana 等镜像）联调时，又暴露两个剩余问题——都是「修复方向对、但覆盖不完整」。

### 6.1 firewall 对「非 root PID1」容器 `permission denied`

**现象**：apply 到 firewall 资源时失败：

```
create sysbox_firewall.mongo_input: firewall mongo_input: driver docker:
  apply ruleset: open container network namespace:
  open /proc/2490347/ns/net: permission denied
```

**根因**：修复 #1 给 agent 加了 `pid: host + NET_ADMIN + SYS_ADMIN`，能 open **root 容器**的 netns，但 open **非 root 容器**的 `/proc/<pid>/ns/net` 还需要 `CAP_SYS_PTRACE`。关键陷阱是：`docker inspect --format '{{.Config.User}}'` 显示为 root 的镜像（mongo:4.0、mysql:5.7、postgres:15 等），其 **entrypoint 会用 gosu 降级到非 root** 作为 PID 1（mongo → uid 999、mysql → mysql、postgres → postgres），所以运行时 netns 的 owner 是非 root，agent open 报 `permission denied`。

实测：mongo 容器 PID1 的 `/proc/<pid>/status` 是 `Uid: 999 999 999 999`；grafana 镜像 `Config.User=472`、jenkins=`jenkins`，同样非 root。而 L2 的 python/struts2（root）firewall 成功——差异就在「运行时 PID1 是否 root」，不是 `Config.User`。

**建议**：`sysbox-agent` 追加 `CAP_SYS_PTRACE`（或直接 `privileged: true`），使 open 任意容器（含非 root PID1）的 netns 都成功。

**cyberfield 侧绕过**：L3 暂去**全部** firewall（分段语义由题面描述承载），等补 capability 后整体恢复。

### 6.2 rebuild 的 `Pool overlaps` 仍未解决（destroy 同步没等网络回收）

**现象**：首轮 apply 失败触发 rebuild 后，g1/g2 在几秒内接连失败：

```
create sysbox_network.lab: create nat network lab: create docker bridge network
  sysbox-nat-lab-cf-<...>-g2-net-lab:
  Error response from daemon: invalid pool request: Pool overlaps with other one on this address space
```

**根因**：修复 #4 让 plain destroy「等 run 到终态」返回，但 **docker 网络的回收是 run 终态之后的动作**（或 network rm 本身异步）。于是 `destroy(g0)` 返回后，g0 的 docker 网络还没真正删除，`apply(g1)` 立刻建同 CIDR 网络（同 `team_index`、不同 `-g<N>` 名）就冲突。

实测时间线：`create 05:26:44 → rebuild 05:27:25 → rebuild 05:27:30 → rebuild_exhausted 05:27:34`——g1/g2 都在 **5 秒内**失败（不是 check 超时，是网络冲突），印证了「destroy 返回后网络仍未回收」。

**建议**：plain destroy 应同步等待 **docker 网络实际回收完成**（不只 run 到终态）；或 apply 前先清掉同 topology 的残留网络。

**cyberfield 侧绕过**：保证 g0 一次收敛（首轮不失败就不触发 rebuild）。但 rebuild 是 cyberfield 的 reset/归档兜底路径，这个竞态会让它不可靠，值得修。

> 更新：sysbox 后续追到更深的根因并修复——provisioner 阶段（connection/WaitReady/runProvisioners）失败只移除 state、不销毁容器，残留容器还附着在 NAT 网络；且网络删除失败只打 warning、无条件移除 state，留下孤儿网络。两处修复（provisioner 失败补 DestroyNode 清理 + 网络删除失败返回 error 不移 state）后 Pool overlaps 消除。

### 6.3 converge 卡死：observe → check 超时 → run 完成上报（三层递进定位）

带 firewall 的多节点赛题（L3）在 apply 成功后无法收敛 `ready`，卡在 `Applied`/`Asserted` 一直 `Unknown`。逐层定位后发现是三个叠加的「无超时/失败被静默」问题：

**第一层：firewall observe 卡死（nftables dump 死锁）** ✅ 已修（PR #25）

- 现象：firewall apply 成功（33 步 0 失败），但 observe（`ObserveRulesetInNetNSFD` 的 `nftables.New(WithNetNSFd)`）对非 root 容器 netns 读回时卡死。
- 修复：nftables「只写不读」——Read 改成 `CheckTarget` 检查 target 存活，不再 dump 读回。

**第二层：check 的 sysbox_exec 无超时** ✅ 已修（PR #26）

- 现象：`executeApply` 里 apply 完成后执行 HCL check 块，`sysbox_exec`（`resolveExecData`）在容器里 exec 命令无超时；带 firewall 时 check 命令的网络被卡住 → exec 无限挂 → run 停在 running → `Applied`/`Asserted` 卡 `Unknown`。
- 修复：`DataExecConfig` 加可选 timeout（默认 30s），`resolveExecData` 用 `context.WithTimeout` 包住 exec。

**第三层：run 完成上报失败被吞** ❌ 当前卡点

- 现象（l3test11，check 超时修复后）：apply run 已 `done`（31 秒，199 步 0 失败，firewall 33 步 0 失败），但 `Applied`/`Asserted` 仍卡 `Unknown`。`sysbox-api` 日志里 `28f8bec3` run_assigned `started`（09:39:01）后再无 `completed`。
- 线索：
  ```
  apply run: op-10d1e4724d5a0eb5b84d90c1e8401e10109beabf448bea6aeb9e420e20f4808d
    started 09:39:01, ended 09:39:32 (done), 199 steps, 0 failed
  sysbox-api 日志：
    09:37:42  152f9303 run_assigned completed
    09:39:00  8a8e27d3 run_assigned started
    09:39:01  28f8bec3 run_assigned started   ← 之后再无 completed
  ```
- 推断：agent 执行完 apply（checkpoint `done`）后，向 api 回传 `completed` 时卡住/失败被吞——对应已知的 `fix/run-completion-reliability` 分支（agent HTTP 无超时 + run 完成上报失败被静默）。
- 建议：合掉 `fix/run-completion-reliability` 分支（`ReportRunComplete` 加超时 + 失败重试，不吞）。

**cyberfield 侧绕过**：暂无——run 完成上报不回传，收敛判定就永远等不到 `ready`。需合掉 run 完成上报的可靠性修复后，L3 才能带 firewall 完整收敛。

## 七、汇总（更新后）

| # | 问题 | 状态 |
|---|---|---|
| 1 | firewall 应用失败（缺 pid:host） | ✅ PR #23 已修 |
| 2 | locals 不能引用变量 | ✅ PR #23 已修 |
| 3 | provisioner file 相对 source 不解析 | ✅ PR #23 已修 |
| 4 | rebuild 异步 destroy 竞态 | ✅ 已修（见 6.2 更新） |
| 6.1 | firewall 缺 CAP_SYS_PTRACE（非 root PID1） | ✅ 已修（apply 成功、分段生效） |
| 6.2 | rebuild Pool overlaps | ✅ 已修（provisioner 清理 + 网络删除不静默） |
| 6.3 | converge 卡死（observe → check 超时 → run 完成上报） | ⚠️ 前两层已修，第三层待合 fix/run-completion-reliability |

**优先级**：当前唯一剩余阻塞是 §6.3 的第三层——run 完成上报（`ReportRunComplete`）失败被吞，导致 apply 成功后 `Applied` 仍卡 `Unknown`。合掉 `fix/run-completion-reliability` 分支即可闭环。

