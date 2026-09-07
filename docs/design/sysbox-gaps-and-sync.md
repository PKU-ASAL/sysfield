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
