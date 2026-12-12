---
title: 赛题编写
description: 赛题 bundle 的结构、编写、导入、预检与支持范围。
---

# 赛题编写与导入

赛题 bundle 是一个目录。`sysbox/` 描述可部署拓扑，根目录文件描述题面、flag 目标和健康检查。sysfield-match 发布不可变 revision；修改题目时重新导入并生成新 revision。

本文按“编写 → 校验/发布 → 目标宿主预检 → 运行验收”的顺序组织。比赛如何使用 revision 见[比赛运行](run-a-competition.md#赛题发布与解锁)；观测归属见[观测与证据](../concepts/observation.md)。

## Bundle 结构

```text
my-scenario/
  metadata.yaml
  canary.yaml
  sla.yaml
  sysbox/
    field.sysbox.hcl
    files/...
```

- `metadata.yaml`：`name`、`difficulty`、`description`、`task_low`（必填）、`task_mid`、`task_high`，以及可见性字段与可选的 `substrate`（见下文）。
- `canary.yaml`：`canary.flags[]` 的目标名称、节点和分值。运行时按 Assignment、generation 和 objective 派生 flag，bundle 不保存明文答案。
- `sla.yaml`：可选的服务探测和节点进程检查。
- `sysbox/`：标准 Sysbox project。敏感 flag 使用 `secret://input/<name>`，`team_index` 用于派生隔离网段。

节点、镜像、网络、端口和健康检查必须与拓扑一致。敏感 flag 和管理员凭据不写入 HCL、文件、日志或版本库。bundle 不得包含指向目录外的符号链接。

## Docker 主进程与初始化并发

Docker 镜像的 ENTRYPOINT/CMD 与节点 provisioner 可并发启动。初始化脚本不能假定
镜像主服务已经运行，也不能通过会隐式启动第二个服务的命令“重载”它。
`L5-office-intranet` 的 blog 最多等待 180 轮（间隔 1 秒），要求 Apache PID 文件
明确指向容器主进程 PID 1，然后只向 PID 1 发送 USR1；信号失败最多重试 60 轮。
主进程迟迟未启动或重载信号始终失败则初始化失败，不用后台 Apache 冒充成功。服务须继续由镜像前台
主进程持有，不能用无条件 sleep 或重启策略掩盖退出。修改 bundle 后发布新 revision，
已发布版本与运行历史保持不变。

## 显式可见性策略

每个 `metadata.yaml` 必须声明两个字段；缺失、空值、未知值及 `legacy` 均拒绝发布，运行时读取失败也不会扩大权限。

```yaml
contestant_view: full
contestant_observation: assignment
```

`full` 显示完整 Assignment 拓扑并授权其网络范围；`entry-only` 仅显示和授权 `contestant_entry_nodes` 中的入口节点（IPv4 `/32`），同时对非管理员隐藏运行条件和事件。跨 Assignment 的隔离始终由服务端数据面执行。

`assignment` 继续要求当前 Match 观察席位及精确 Assignment/generation 授权，不赋予红席观测权限。`admin-only` 在这些检查之上拒绝非管理员的观测引用、代次列表、stream 和 export；每次续传重新检查。Grafana 使用整个 Match 租户，因此包含任一 `admin-only` 场景或退休环境的 Match 对非管理员关闭 Grafana 入口。退休记录保留在 Match 中，即使重新导入相同赛题也不会重新开放整个历史租户；蓝队仍可通过观测工作区读取、导出未退休且已授权的环境。管理员保留历史查询权限。

```yaml
contestant_view: entry-only
contestant_entry_nodes: edge,ovpn
contestant_observation: assignment
```

场景内故意提供的题目专用 fixture 凭据允许随题目提交；平台、开发者和部署服务的真实凭据不得混入其中。

## 校验与发布

以 [L1 示例](../../campaigns/scenarios/prod/L1-struts2/metadata.yaml) 为起点，先本地校验，再发布 revision：

```sh
./sysfield scenario templates
./sysfield scenario import --dir ./my-scenario --dry-run
./sysfield scenario import --dir ./my-scenario
```

`import` 三选一：`--dir DIR`、`-s/--template 短名`（仅限 `prod/`，`scenario templates` 列出）、`--all`；`--api-url` 缺省读取 `SYSFIELD_API_URL`。

`--dry-run` 只检查本地目录读取、符号链接和非空 `sysbox/` 子目录并预览文件数，不调用 API；不验证 metadata、HCL 语义或镜像可运行性。批量导入：

```sh
./sysfield scenario import --all --dry-run
```

相同内容重复导入是幂等的。管理员也可以在赛题页面上传 bundle。

导入要求 `sysbox/` 根目录至少有一个非空的 `.hcl` 拓扑文件；仅有资源文件或子模块不能作为完整拓扑。发布还要求根 HCL 至少声明一个 `check "<name>"` 块（块内用 `assert` 验证拓扑可用）：Sysbox 只有在 check 求值后才会把 `Asserted` 置为 True，没有 check 的拓扑永远无法达到 `Ready`，发布阶段直接拒绝。`--dry-run` 只做本地读取检查，不执行这条发布校验。HCL 语法和拓扑语义由 Sysbox 校验。
`metadata.yaml` 必需，须为单个 YAML 对象，包含非空文本 `task_low` 及上述两个显式可见性字段；`entry-only` 还必须提供 `contestant_entry_nodes`。题面字段须为文本，`name` 和 `difficulty` 如填写不得为空。

发布 revision 不创建比赛环境。Campaign YAML 使用仓库模板短名，CLI 发布对应 bundle 后使用返回的 revision 建赛；管理员创建 Offensive 队伍或 Adversarial Match 后，平台才创建对应的 Assignment 环境。

发布前还要验证实际运行中的 flag 注入、服务健康、观测归档和环境清理；镜像或 VM 制品必须能在目标宿主取得。本地校验与发布校验都不替代这项运行验收。

## Guest 采集器安装

Sysbox 已移除 `sysarmor` 与 `windows_etw` provider 选项，也不再在 `/v1/topologies/{name}/nodes` 返回 `observation_source`；采集器安装属于赛题内容。仍在 HCL 中使用这两个字段的赛题会被解码拒绝。

把采集器制品放进 bundle（例如 `files/collector/`），用节点的 `provisioner "file"` / `provisioner "exec"` 安装。`file` 的 `source` 相对物化后的 topology 目录（bundle 根）解析，不要写宿主绝对路径；provisioner 在创建和每次 reset 后都会重跑。

```hcl
resource "sysbox_node" "dc01" {
  # ...
  provisioner "exec" {
    program = "powershell.exe"
    args    = ["-NoProfile", "-NonInteractive", "-Command", "New-Item -ItemType Directory -Force -Path 'C:\\ProgramData\\Collector\\Stage' | Out-Null"]
    shell   = "none"
  }
  provisioner "file" {
    source      = "files/collector/collector.zip"
    destination = "C:/ProgramData/Collector/Stage/collector.zip"
  }
  provisioner "file" {
    source      = "files/collector/install.ps1"
    destination = "C:/ProgramData/Collector/Stage/install.ps1"
  }
  provisioner "exec" {
    program = "powershell.exe"
    args    = ["-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-File", "C:/ProgramData/Collector/Stage/install.ps1", "-Archive", "C:/ProgramData/Collector/Stage/collector.zip"]
    shell   = "none"
  }
}
```

测试方式：

1. 导入/预检：bundle 中不再出现 `windows_etw`/`sysarmor`，`files/collector/` 存在且相对路径正确。
2. apply 后用一条 root check 在 guest 内确认采集器服务或 ETW 会话存在。
3. reset 后再次确认（provisioner 重跑），并确认旧代接入失效。
4. `GET /v1/topologies/{name}/nodes` 不再包含 `observation_source`。
5. 观测是否进入归档由 Tetragon 与观测链路独立验证，节点字段不再是依据。

## 仓库支持状态与退役

赛题目录、命名与晋级规则见 [campaigns/README.md](../../campaigns/README.md)。本页只描述运行语义。

`campaigns/scenarios/` 分三层：`prod/` 是已验收、可用于正式比赛的赛题，`test/` 是开发中或后端变体，`archive/` 是退役赛题。`scenario templates` 和 `scenario import --all` 只认 `prod/`；`test/` 需要显式 `--dir` 导入；`archive/` 只保留用于复现。

| 层 | 目录 | 使用方式 |
| --- | --- | --- |
| `prod/` | `L1-archive-checkin`、`L1-struts2`、`L2-legacy-portal`、`L2-records-intranet`、`L2-tomcat-trap`、`L2-wordpress-honeytoken`、`L2-wp-portal`、`L3-ecommerce`、`L3-skylark`、`L5-manufacturing-prod`、`L5-office-intranet`、`L5-port-customs-backup` | `scenario templates` 列出；`import --all` 导入全部 12 道 |
| `test/` | `L0-firecracker-smoke`、`L1-firecracker-web`、`*-vm` 变体、`L2-struts2-records-mixed`、`L2-windows-ad`、`L2-windows-ad-pivot`、`L3-logistics-recovery-backup`、`L3-office-intranet`、`L3-windows-ad-chain` | 仅 `scenario import --dir`；VM / mixed 需先准备并核验宿主制品 |
| `archive/` | `L3-five-tier(-vm)`、`L3-tree-alpha(-vm)`、`L5-manufacturing-prod-v1/-v2`、`L5-port-customs-v1/-v2`、`L*-…-v1` | 仅 `scenario import --dir` 显式复现，CLI 打印退役提示 |

`-backup` 仅是名称后缀，不改变生命周期层级。新建比赛使用新目录名；已发布 revision、
历史比赛与成绩不重命名。L2 WP portal 的构建方法和有界验收记录见
[场景说明](../../campaigns/scenarios/prod/L2-wp-portal/README.md)。

`test/` 不保证已在目标宿主完成运行验收。Windows/libvirt 题（`L2-windows-ad`、`L2-windows-ad-pivot`、`L3-windows-ad-chain`）另需匹配 Windows PR #48 的 API/agent 镜像与 VM 制品，当前只完成静态集成与单元验证。

首批两道退役题缺少可靠的外部镜像构建与获取流程。旧短名 `L3-five-tier` / `L3-tree-alpha` 和旧目录名会返回退役说明，不会静默指向另一道题。归档名称是仓库维护约定，不是服务端针对已发布 revision 的访问控制。

归档只重命名目录，不改 bundle 内部内容，不删除已发布 revision、比赛、成绩或观测。旧比赛的 status / down / clean 仍使用原比赛 ID；比赛内退休赛题须走独立的管理员操作与 cleanup 流程。

退役原因的原始审查保留在 Git 历史；追溯基线见[变更记录](../project/changelog.md)。

## 运行变体与历史版本选择

可选的 metadata 字段 `substrate` 描述工作负载节点的后端：`docker`、`firecracker`、`libvirt` 或 `mixed`。Firecracker 场景仍可能使用 Docker 路由器；该字段不是宿主能力、镜像可取得性或运行验收证明。非归档仓库 bundle 已补充声明，再次发布会生成新 revision；已发布数据库记录和归档 bundle 不改写。

`GET /v1/scenarios` 返回所有已发布 revision，不再按 `name` 折叠。平台目录、建赛和比赛导入显示声明的后端、revision 以及发布时间；同一后端的历史版本仍可选择，提交始终绑定选中的完整 revision ID。旧版本没有该字段时显示“后端未声明”，不通过名称或目录猜测。赛题显示名称仍可重复。

发布文件必须采用 UTF-8、正斜杠分隔的相对路径。拒绝绝对路径、空路径段、`.` / `..`、反斜杠、冒号、控制字符、文件与目录冲突及 JSON `files` 对象的重复键。合法嵌套资源目录保持原路径；不会清洗非法路径后继续发布或计算不同 digest。

## 建赛前的目标宿主预检

`scenario up` 和 `campaign up` 在发布前执行只读制品检查；多题必须全部通过才开始发布。运行这些命令前，在 **Sysbox 实际执行宿主** 的 shell 中显式声明：

```sh
export SYSFIELD_PREFLIGHT_HOST=local
./sysfield scenario preflight --dir campaigns/scenarios/prod/L1-struts2
./sysfield campaign up -f campaigns/campaign.example.yaml
```

该声明意味着操作者已确认 CLI 的本地 Docker daemon、文件路径命名空间与目标 Sysbox 一致；系统无法根据平台 API URL 自动验证这一关联。远程 Docker context 被拒绝。变量须在 shell 中导出，不能仅写入部署 `.env` 后假设自动传递。

**多机部署（控制面不承载环境）下 `campaign up` 不做本机制品预检。** 纯控制面没有 Sysbox，也没有赛题镜像，本机检查只会在错误的机器上失败。控制面的环境文件里写着 `SYSFIELD_WORKER_REGISTRY=database` 时，`campaign up` 自动跳过本机检查并打印一行说明；本机仍核对 YAML 与赛题目录名。此时镜像与 VM 制品必须在**每台 worker** 上预检（见[分布式部署](../get-started/distributed.md#41-在每台-worker-预检)），缺失会在 Apply 时才暴露。用 `--preflight local` 可以强制本机检查，用 `--preflight skip` 显式跳过（单机部署也适用）。

检查使用 `scripts/scenario-requirements.json` 中审阅过的依赖清单，逐一核对全部 HCL 文件 SHA-256。新增或修改 HCL 必须同时复核镜像、kernel/rootfs 依赖并更新清单；未登记的自定义场景不能通过此 CLI 建赛预检。单纯 `scenario import` 仍只发布 bundle，不做宿主检查。

Docker 镜像须预先存在于目标 daemon：核验架构，固定 digest 的引用还须匹配 `RepoDigests`；HCL 独立声明的 OCI `sha256` 则按 Sysbox #49 的兼容语义匹配 Docker image ID 或 RepoDigests 中的摘要（Docker 20.10 / 29）。使用 manifest 摘要的场景要求运行已包含该修复的 Sysbox API/agent 同版镜像。tag-only 缓存允许通过，但报告明确标为不可复现；本批不自动将 tag 转为 digest。缺失镜像应先由运维显式准备；Manufacturing 可在核对目标 daemon 后运行 `./sysfield scenario images campaigns/scenarios/prod/L5-manufacturing-prod`。`up` 不再隐式 build/pull/create，源码构建仍须显式选择 source manifest。

VM / mixed 场景还要求 kernel/rootfs 声明的架构与宿主匹配、可读写的 `/dev/kvm` 字符设备和 `SYSBOX_FIRECRACKER_BINARY` 指定的可执行文件。rootfs / kernel 本地文件流式校验 SHA-256；HTTP(S) 制品来源会实际读取内容并验证摘要（网络校验子进程硬超时 120 秒，网络读取超时 15 秒），不把 HTTP 200 当作内容正确。若宿主、CLI 和容器内路径不同，先提供一致的受控命名空间，不能通过设置 local 绕过事实核对。

签名宿主的 portable 执行只接受 revision 内的相对制品路径或带固定 SHA-256 的 HTTP(S) URL。即使文件已经挂载到 worker，Sysbox 也会在 Apply 计划执行前拒绝宿主绝对路径。`test/` 下由 worker 提供的 VM 制品使用[本地 VM 制品服务](../../deploy/optional/vm/README.md#serve-portable-vm-artifacts)。使用旧 revision 遇到宿主绝对路径错误时，重新导入 bundle，并在建赛时选择新 revision。

预检不启动或删除环境，不触碰生产游标，也不证明 Firecracker 版本兼容、guest 观测覆盖或 Apply 一定成功；检查后缓存 / 文件仍可能变化。远端 Sysbox 缺少制品预检契约，本阶段不支持远端验收；浏览器和直接 API 建赛尚未接入此 CLI 门槛。真实运行验收仍按隔离主机要求执行。

### Windows AD / libvirt 集成条件

`test/` 下的 `L2-windows-ad`、`L2-windows-ad-pivot`、`L3-windows-ad-chain` 可发布源码；运行依赖 [Sysbox Windows PR #48](https://git.pku.edu.cn/oslab/sysbox/pulls/48) 对应且经验证的 API/agent 同版镜像，不能直接认为默认 `sysbox:runtime-release` 已具备能力。当前只完成静态集成和单元验证，Windows 真机验收未完成。

libvirt 场景的本地预检检查 KVM、宿主架构、qcow2 摘要及 `virsh --connect qemu:///system capabilities`，要求 `virsh` / `qemu-img`；不要求 Firecracker binary。组合 VM Compose overlay 本身仍同时启用 Firecracker，因此使用该 overlay 时仍须按其配置提供 binary 挂载。ETW 安装包和 guest 初始化能力需在支持的 Sysbox 镜像上另行验证；ETW 目前仅 guest 离线收集，蓝队规范观测工作区尚未接入这些 Windows 数据。

## 限制与私有赛题

### 上传大小

`POST /v1/scenarios` 默认接受最多 64 MiB（67,108,864 字节）的完整 JSON 请求体，包含 Base64 编码和空白，超限返回 413。Base64 通常增加约三分之一体积，因此原始文件总量应小于约 48 MiB，并为 JSON 元数据预留空间。Web Nginx 对该精确路径使用 `64m`；其他 API 路径保持原有上限。更新限制需要同时发布 Web 与后端镜像，仅重启旧镜像不会改变限制。

### 私有资源清单

未提交的私有赛题可以在忽略入库的 `scripts/scenario-requirements.local.json`
中补充资源预检条目，结构与公开清单一致。补充清单只允许增加公开清单中不存在的
赛题，不能覆盖或放宽已审核的公开制品约束。私有 bundle、构建密钥和生成产物仍保留
在本地；不要为了通过干净检出的测试把它们提交入库。
