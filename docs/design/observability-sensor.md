# 观测侧设计：轻量过渡 + SysArmor 接入需求

当前实现补充（2026-10-02）：原文采用稳定命名的 JSONL 分段并持久补发；observations 目录引用写入已接通。以 [观测持久投递](observation-delivery.md) 为准，下文的“无写入方”是历史状态。

日期：2026-09-07
状态：待评审
前置：`docs/design/architecture-gaps-and-direction.md`（边界推演）、`docs/design/gaps-and-remediation.md`（缺口清单）

本文定义观测侧的两件事：**给 SysArmor 的能力需求**（待同步给 sysarmor-project），以及**SysArmor 接入前的轻量过渡方案**。两者的分界是「采集实现」可换，而「观测链路」稳定。

## 一、决策基线

已拍板的三个决策（`architecture-gaps-and-direction.md` 讨论产物）：

- **决策 B**：先后演练——红队先打留痕，蓝队后入场溯源 + 加固。
- **决策 A**：蓝队环境内 SSH/sudo（和红队一样 wg 接入，多一份管理凭据）。
- **决策 3**：防御判定 = 检出 + 加固。

观测侧因此要支撑的核心链路：

```
红队攻击 → 每节点采集留痕 → 汇聚到「每拓扑观测层」 → 蓝队读痕迹 → 溯源 + 加固
```

架构锚点（`architecture.md` 217）：观测数据**只存引用，不存原文**；CyberField 只落 `observations` 表（`source + external_ref + metadata`）。

## 二、给 SysArmor 的需求（待同步）

### 需求 1：file sink —— 导出事件到本地文件

**现状**：SysArmor 的 `local.export.*`（`retry_initial/retry_max/request_timeout/wire_compression`）是「**上报到平台**」的语义，不是「写文件」。本地事件存成「事件段」（`local.storage.segment_size=64MiB`，`local.state_path`），但只能靠 `sysarmorctl event watch/get` 读，没有「持续导出成文件」的 sink。

**需要**：给 `local.export` 加一个 `file` backend，让 agent 把事件段持续轮转写成 JSONL 文件到指定目录，供外部「每拓扑观测层」收集。建议配置形状：

```yaml
local.export.backend: platform | file        # 新增 file
local.export.file.dir: /var/lib/sysarmor/export
local.export.file.max_bytes: 1GiB            # 轮转上限
local.export.file.max_segments: 16
```

**动机**：观测汇聚层不想接整套平台（Gateway/Kafka/OpenSearch），只想「收文件」。file sink 是让 SysArmor 能作为「每拓扑观测层」的采集源的最小改动。

### 需求 2：确认 linux-container profile 齐全

`docs/operations/deployment.md:190` 已声明 `linux-container` profile（不使用 systemd、`scope = namespace/self`、entrypoint 先启 Agent 再启业务）。这是装进赛题 docker 节点（`sysbox_image`）的前提。需确认当前 release 已包含、且 `namespace/self` scope 在容器内可用。

### 需求 3：加 file sink 后再 release 一版

当前最新 tag `v0.1.0-rc.5`（pre-release）。建议顺序：**先加 file sink → 再 release**（rc.6 或 stable），否则集成到赛题后又要为 file sink 再发一版。赛题的 `sysbox_image` 构建依赖 release 里的 `linux-container` 安装入口。

## 三、轻量过渡方案（SysArmor 接入前）

原则：**观测链路稳定，采集实现先用最轻的跑通**。SysArmor 接入后只换「采集」这一段，汇聚/映射/读取不变。

### 3.1 分阶段

```
现在（轻量）  采集 = host 单 Tetragon（--pid=host）+ cyberfield-obs label 路由，syscall 级、和 SysArmor 同源
最终          采集 = SysArmor agent（linux-container + file sink）
```

两个阶段共享同一套「汇聚 → 映射 → 读取」链路，只有「采集实现」不同。**不设「日志文件收集」阶段**——应用日志「有就有、没有就没有」，不能作为观测数据的稳定来源。

### 3.2 轻量方案：host 单 Tetragon + cyberfield-obs（现在的起点）

> 更新：本节描述的是**已实现**的形态（`cmd/cyberfield-obs`），取代早期草案的「每节点裸 Tetragon + 观测汇聚节点」。二者取舍见 §3.3。

**采集**：宿主机跑**一个**裸 Tetragon（`--pid=host`），全局采集所有 syscall 事件（靶场节点 + 宿主机 + 其它容器），`tetra getevents -o json` 输出 JSONL 到 stdout。每个事件带 `process.docker`（容器 id，可能是 sysbox 的 inner id）与 `pid`（host pid）。

**路由**：`cyberfield-obs` 消费该 JSONL 流，把每条事件反查回它的 `sysbox.topology` label，落到 `$CYBERFIELD_DATA_DIR/campaigns/observations/<topology>/events.jsonl`。目录只按 topology 分：obs 是**竞赛盲**的，而 topology 名 `cf-<campaign_id>-<team_id>-<short>-g<N>` 里 campaign 与 team 的边界在字符串上不可恢复（两者都可含连字符），任何解析都是在编造归属。campaign 归属由能读数据库的消费者负责（见下方「映射」）。

```
host 单 Tetragon（tetra getevents -o json）
      └─▶ cyberfield-obs ──▶ campaigns/observations/<topology>/events.jsonl（仅赛题节点事件）
```

- 反查链：`process.docker`（inner id）→ `docker inspect` 读 `sysbox.topology`；inner id 反查不到时，回退 `pid → /proc/<pid>/cgroup → docker-<id>.scope`（outer id）再 inspect。
- **只留赛题节点事件**：无 `sysbox.topology` label 的事件（宿主机进程、非 sysbox 容器）直接丢弃，不落盘——观测只采集 sysbox 启动的赛题节点，不存宿主机噪声。
- 无需「观测汇聚节点」：label 即拓扑，事件直接落到对应拓扑目录，天然按拓扑隔离。

**映射**：CyberField 落 `observations` 表，`external_ref` 指向 `campaigns/observations/<topology>/events.jsonl`——引用按 topology（事件流的身份）而不是 campaign。**写入方目前不存在**：本仓库没有任何 INSERT，也没有接收观测的 HTTP 端点，这是已知功能缺口；实现它时按上面这条路径，不要按名字去推 campaign。

**读取**：蓝队 dsh 通过 `GET /v1/assignments/{id}/observations` 拿引用，去对应 topology 目录读事件，溯源 + 加固。

**为什么裸 Tetragon 是对的选择**：它和 SysArmor 的 sensor 后端**同源**——SysArmor 就是「Tetragon 采集 + Agent 管理 + 检测 + 上报」。用裸 Tetragon 起步，最终换成 SysArmor 时，采集语义不变，只是从「裸 Tetragon」升级为「SysArmor 管理的 Tetragon + Agent + 检测」，几乎是无缝迁移。

### 3.3 平滑迁移路径（含 host vs per-node 取舍）

早期草案是「每节点裸 Tetragon（`namespace/self`）+ 每拓扑观测汇聚节点」。实现时改成了「host 单 Tetragon + label 路由」，理由是：

- 赛题节点用 vulhub 镜像，**不保证能在镜像内安全装/起 Tetragon**（非 root、无 systemd、镜像尺寸），per-node 采集对镜像侵入重。
- host 单 Tetragon 是**零侵入**：采集器不进赛题，只在宿主机按 label 分拣，赛题节点无法感知/破坏观测。
- 代价是 host 全局采集体量大、有宿主机噪声——用 `cyberfield-obs` 在落盘前丢弃无 label 事件化解。

```
裸 Tetragon（host 单实例 + label 路由）→ SysArmor agent：
  采集：裸 Tetragon（--pid=host）→ SysArmor agent（linux-container + file sink）
  路由/映射/读取：不变（「label → topology 目录」= 「每拓扑汇聚」语义；observations 引用 + 蓝队读不变）
```

### 3.4 异构拓扑：host Tetragon 只覆盖 docker，VM 需 guest 内采集

§3.2 的「host 单 Tetragon」有一个隐含前提——**所有赛题节点都是 docker 容器（共享宿主机内核）**。一旦赛题混入 firecracker/libvirt VM 节点，这条链路断在两层：

1. **采集层**：宿主机 eBPF 只看到宿主机内核里的进程。docker 容器共享宿主机内核，容器内进程对 Tetragon 可见；VM 有独立 guest 内核，VM 内进程的 syscall 不经过宿主机内核，宿主机 Tetragon 只能看到 `firecracker` vmm 进程、看不到 guest 内的攻击行为。
2. **路由层**：cyberfield-obs 的分组 key 来自 `docker inspect` 反查 `sysbox.topology` label。VM 节点没有 docker id、没有这个 label，反查链整条断掉，事件被当「无 topology」丢弃。

因此**异构拓扑必须分 substrate 采集，但观测语义和数据结构要对齐**：

| 维度 | docker 容器节点 | firecracker/VM 节点 |
|---|---|---|
| 采集位置 | 宿主机 host Tetragon | guest 内采集器（SysArmor guest/linux-container profile，或 VM 内裸 Tetragon）|
| 事件如何出环境 | ——（进程本就在宿主内核）| guest 内 file sink 导出到宿主机共享卷 |
| 事件 schema | Tetragon `process_exec`/`process_exit` | 同一 Tetragon schema（SysArmor 与裸 Tetragon 同源）|
| topology 标识 | `sysbox.topology` docker label | sysbox 对 VM 节点给出的**同一 topology 名**（载体不同，例如节点元数据/文件）|
| 落盘路径 | `campaigns/<cid>/observations/<topology>/events.jsonl` | **同一路径** |

**对齐的关键**（观测语义贯穿 substrate 的三条不变式）：

1. **事件 schema 不变**：docker 和 VM 节点的事件都是 Tetragon 的 `process_exec`/`process_exit`（`binary`/`arguments`/`pid`/`uid`/`cwd`），蓝队读到的留痕不因 substrate 而异。
2. **topology 名是唯一路由 key**：sysbox 是 topology 名的唯一来源——无论 substrate，一个 assignment 的每个节点都归属同一个 topology 名。观测按 topology 名路由，不关心底层是 docker 还是 VM。
3. **落盘与引用不变**：两个 substrate 的事件汇到同一个 `campaigns/<cid>/observations/<topology>/events.jsonl`；CyberField 的 `observations` 表仍只存 `external_ref`，蓝队读同一份文件。

**实现要点**（等真正上 firecracker 赛题时再做）：
- cyberfield-obs 的输入从单一 `tetra getevents`（host）扩展为「host 事件流 + 各 VM 导出的文件」，按 topology 名统一路由。
- sysbox 对 VM 节点提供 topology 标识（label 之外的载体），cyberfield-obs 据此分组。

这样「host 单 Tetragon」作为轻量阶段的 docker 覆盖是完整的；VM 节点的观测只是「采集位置 + topology 标识载体」两个**局部替换**，不改观测语义和数据结构——这正是 §3.1「采集实现可换、观测链路稳定」在异构 substrate 上的延伸。

## 四、不变式（贯穿两阶段）

1. **采集 host 单实例（覆盖 docker）**：宿主机一个 Tetragon 全局采集 docker 节点，采集器不进赛题（零侵入、不可被感知/破坏）；VM 节点由 guest 内采集器覆盖（§3.4）。
2. **汇聚按拓扑 label**：`cyberfield-obs` 按 `sysbox.topology` label 把事件落到 `campaigns/observations/<topology>/`，天然按拓扑隔离；无 label 的宿主机事件丢弃。目录不含 campaign 层（obs 竞赛盲，见 §3.2）。
3. **CyberField 只存引用**：`observations` 表存 `external_ref`，原文永远在 `campaigns/observations/<topology>/events.jsonl`。
4. **蓝队同构接入**：蓝队 dsh 走和红队一样的接入，读引用溯源，不特殊对待。
