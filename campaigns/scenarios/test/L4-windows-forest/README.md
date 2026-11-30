# L4 — Globex 并购 Aurora（Windows 多林 AD）

九节点双森林 AD 赛题：Globex（`globex.local`）并购 Aurora（`aurora.local`），单向信任（Aurora 信任 Globex；实现上 Aurora 侧 TDO 应为 `Outbound`）+ selective auth，跨林终点是 Aurora 皇冠珠宝。独立设计、不继承仓内 stage2/3 蓝图。

## 速查：要多少资源、跑多久

| 项 | 数值 |
|---|---|
| **节点数** | 9（4 docker + 5 libvirt Windows Server 2025）|
| **启动耗时（正常宿主）** | **≈ 1 小时 20 分**（*旧基线* bake 镜像实测；分层镜像下的正式值待测）|
| **启动耗时（高负载 / 磁盘接近满）** | 3 小时 25 分（旧基线实测最坏）|
| **内存** | 声明 **30 GiB**，实测驻留 ≈ 30 GiB |
| **vCPU** | 22 |
| **存储（镜像，一次性）** | **≈ 20 GiB**（Windows 分层链 base 14.4 + management 2.2 + ad-ds-role 2.5 GiB；4 个 docker 镜像 ≈ 2.8 GiB）+ SQL 介质 249 MiB |
| **存储（每轮运行期）** | **≈ 12 GiB 差量**：`windows_cache` 让每台 Windows 的 overlay 直接以只读层为 backing，只写变化（实测五台合计 12.4 GiB）|
| **建议预留** | **≥ 80 GiB** 可用磁盘 + **≥ 48 GiB** 内存 |

### 逐节点耗时（旧基线，单位分钟）

| 阶段 | 正常 | 高负载 |
|---|---|---|
| 镜像 staging | 6–8 | 20–36 |
| `dc01` | 8 | 42 |
| `dc02` | 11 | 24 |
| `monitor` | 13 | 25 |
| `sql` | 20 | 34 |
| `border` | 20 | 43 |
| 4 个 docker（edge/portal/backend/app）+ 网络 | < 1 | < 1 |

> 两个会显著拖长耗时的因素（都已实测）：
> **① 宿主负载**——load 600–1500 时单节点从 7 分钟涨到 25 分钟，极端情况撞上 sysbox 的
> QGA 就绪超时直接失败（该窗口已从 10 分钟放宽到 20 分钟）。
> **② 磁盘余量**——旧基线每轮为每台 Windows 复制整盘，93% 占用时单节点复制从 5–8 分钟
> 退化到 25–40 分钟。改用 `windows_cache` 分层后不再整盘复制，但 backing 链的随机读仍依赖磁盘。
> 失败重试**不会自动清理**（每轮留下 `sysbox-lv-*`），几轮就吃满磁盘。每轮验收前先 `destroy` 并清残留。

### 平台版本

| 项 | 值 |
|---|---|
| 底层平台 | sysbox `feat/l4-windows-forest`（基于 `feat/windows-network-init`）。需要 `windows_cache`、`guest-set-time`、QGA 32K 写分块、`network_init = "preconfigured"` 配 Windows 地址、路由验证轮询 |
| 协议 | `sysbox-runtime-v1`（2026-10-07 由 `cyberfield-runtime-v1` 改名，capabilities 语义不变）。cyberfield 侧两个名字都接受 |
| 宿主工具链 | Linux x86_64 + KVM；libvirt 8.0.0 / QEMU 6.2.0 / Go 1.26.1 |

### 部署前置条件（实测踩出来的，缺一不可）

| 条件 | 为什么 |
|---|---|
| **QGA `guest-set-time` 对齐时钟** | 镜像 bake 的时区与宿主不同，首次启动偏 7–8 小时，超过 Kerberos 5 分钟上限。该能力在 sysbox 的 Windows 分支上，生产 `0e2a9c0` 没有 |
| **QGA 就绪窗口 ≥ 20 分钟** | 10 分钟在宿主 load 20+ 时不够，DC 明明健康却报超时 |
| **QGA 文件写 ≤ 32 KiB 分块** | 48 KiB 分块 base64 后正好 64 KiB，会被信封检查拒绝。**大文件（249 MiB SQL 介质）必失败**，小脚本不受影响 |
| **宿主 `docker` CLI ≥ API 1.44** | sysbox 预检用 `docker version` 探测 daemon；Debian `docker.io` 的 20.10（API 1.41）对 Docker 29 daemon 直接失败，会让**任何含 docker 节点的 apply** 在入口中止 |
| **libguestfs 用较小的内核树** | 构建 Windows 镜像时 supermin 要拷内核模块；用宿主内核（6 GB 模块）会撑爆 appliance |

两条与 L4 拓扑直接相关的：

- **docker 节点必须写 `entrypoint = ["/bin/sh", "-c"]`**。只写 `command` 时，nginx/node 这类
  自带 ENTRYPOINT 的镜像会被 sysbox 在 provisioner 之后用后台任务重新拉起镜像命令，
  而那条路径要求 host-supervisor 签发的 execution grant。
- **常驻服务用 `nohup … &`，不能用 `background = true`**，原因同上。

跨林落点（border 的 `federation` 共享）在**入域后第二次重启之后**才建立：`AddAccessRule`
要解析 `GLOBEX\fed-svc`，安全通道未就绪时报 `The trust relationship ... failed`。
`border_healthy` 因此同时等 `channel-ok` 与 `border-flag-ready`。

## 文件

```
sysbox/field.sysbox.hcl            # 拓扑：4 docker + 5 libvirt Windows
sysbox/files/edge|portal|backend   # S1 链式入口（sourcemap 泄露 → SSRF → 配置泄露 → RCE sink）
sysbox/files/app/                  # Tomcat 配置与反序列化 sink 的落地文件
sysbox/files/windows/              # forest-*.ps1（题目）+ promote-domain.ps1 / install-sql-express.ps1（通用）
metadata.yaml / canary.yaml / sla.yaml / observation.yaml
```

`promote-domain.ps1` 会先查 pending restart：分层镜像首次启动常带一个未完成的重启，
此时 `Install-ADDSForest` 会拒绝执行（"Role change is in progress or this computer needs
to be restarted"）。脚本把续跑任务注册在开机自启，遇到 pending restart 就先重启，由续跑
任务在干净的下一次启动里建林；建林完成后的那次重启再由续跑任务跑 `forest-*-dc.ps1`。
所以每台 DC 至少重启两次，这是设计行为，不是卡住。

`promote-domain.ps1` 和 `install-sql-express.ps1` 是 sysbox 仓库提供的通用脚本，随 bundle
一起发布，保证 revision 自包含；它们的契约见设计文档 §5.4 / §5.5。

bundle 里**只有**上面这些（发布会把整棵目录打包成不可变 revision，多一个文件就多一份
digest）。镜像构建上下文与验收脚手架不在 bundle 内，见 `deploy/vm/images/l4-forest/`：
`app.Dockerfile` + `appctx/`（JDK/Tomcat/commons-collections，未入库）、
`accept.sh` 与 `acc-*.ps1`（S1–S6 验收）。Windows 镜像不再由本仓库构建，改用 sysbox 的
`windows_cache` 配方，见下节。

## 攻击链（五段）

1. **链式入口** portal（JS bundle/sourcemap 泄露）→ SSRF → backend（配置泄露）→ app（**CVE-2025-24813 Apache Tomcat partial PUT → 反序列化 RCE**）→ `svc-web` + flag1。
2. **AS-REP + Kerberoast**（`svc-vault` 无预认证 + `svc-sql` 弱口令 SPN）→ SQL 客户主数据 flag2。
3. **RBCD + 约束委派 + DCSync**（中间账号建机器账户 → 接管 SQL$ → 约束委派上 DC → DCSync → 金票）→ flag3。
4. **单向信任 + 影子外国管理员**（看懂方向 → 降服 `GLOBEX\fed-svc` → selective auth 穿越 → 读 border 的 `federation` 共享）→ flag4。
5. **皇冠珠宝**（`svc-fed` 只有复制权 → DCSync → EA 金票 → 读 `dc02`）→ flag5。

## 交付状态（诚实的缺口）

- ✅ **可交付骨架**：HCL 拓扑、S1 三跳容器代码、Windows 侧 PowerShell、元数据，均按实体文件落盘。
- ⚠️ **S1 RCE sink 已验证，入口链尚未验收**（CVE-2025-24813 + CC6/commons-collections 3.2.1 + JDK 8/23）：
  之前的 `cp` / `touch` 标记测试是直接向 app 发 PUT，只证明 sink 可执行，不能证明 edge → portal → backend → app 的选手入口完整。
  portal preview 现已修正为转发 GET/PUT、请求体和端到端请求头；节点现有 v3 实例仍是修正前部署，需重新部署后再做入口验收。依赖见 `files/app/BUILD-RECIPE.md`。
- ✅ **分层镜像已构建，digest 已钉**：`field.sysbox.hcl` 里三层 `windows_cache` 声明与
  `app_img` 均为真实 sha256，`scripts/scenario-requirements.json` 登记了每个制品的摘要，
  `make scenario-up` / `make campaign-up` 发布前会做只读预检。
- ✅ **实例期建域已验证**：`dc01` 从零建出 `globex.local`、`dc02` 建出 `aurora.local`，
  重启续跑与 `forest-*-dc.ps1` 均完成。
- ✅ **实例期装 SQL 已验证**：249 MiB 介质经 QGA 传入 guest，`install-sql-express.ps1`
  安装后服务 Running，`forest-a-sql.ps1` 入域并写入 CRM 数据（`sql-flag-ready=True`）。
- ✅ **节点 v3 部署通过**：17/17 资源健康，同一 HCL 再计划为 17 项 no-op。此项只代表部署与幂等性通过，不代表攻击链通过。
- ✅ **完整解题链已通过**：2026-11-11 在 codex 基线 v3 环境上端到端红队 walkthrough，
  S1–S5 五个 flag 全部从攻击路径真实取得（partial PUT RCE → Kerberoast → RBCD/DCSync/金票 →
  跨林 selective auth → EA 金票 SID History）。**[writeup.md](writeup.md) 是分层基线上的实测记录**，
  与旧基线不一致的三处（RBCD 写入者、金票加密类型、DC 主机名）以那份为准。S3 的 SQL$ 委派目标
  此前写死旧 DC 主机名，已改为动态发现（sysprep 后 DC 主机名随机）。
- ⛔ **G2 Windows 观测未实现**：Sysmon/EVTX 导出是平台缺口，本场景不假装"已装好"。
  蓝队在这道题上只能看到 4 个 docker 节点的事件。

  平台上 `windows_etw = true` 是可用的（sysbox 的 `BootstrapProvisioners` 会在 guest 启动后
  装独立采集器，且与 `network_init` 模式无耦合），但本批**没有采用**：需要的两个制品
  `vm-artifacts/windows-etw/{sysarmor-windows-etw.zip,install-windows-etw.ps1}` 当前环境里
  没有合规版本（现有 zip 是 managed 版，installer 要求 `-ManagerUrl/-EnrollmentToken/
  -ArchiveSha256`，与 `-Archive` 单参契约不符）。补齐制品后给五台 Windows 的
  `provider "libvirt"` 各加一行即可启用，届时需要同步更新
  `tests/python/test_windows_ad_scenarios.py` 的 L4 断言。
- ✅ **参赛者只授权到入口**：`contestant_view: entry-only` + `contestant_entry_nodes: edge`，
  隧道只放行 edge 的 /32；其余八台必须自己打穿。

## 部署前置（sysfield 侧，本机验收实测）

这道题比现有 Windows 题重得多，默认值不够用。三处必须显式设置，否则 apply 会在半途被掐断：

| 设置 | 值 | 原因 |
| --- | --- | --- |
| `SYSFIELD_APPLY_TTL` | `150m` | 默认 12s（compose 缺省 25m）。5 台 Windows 的建域 + 重启 + 域服务起来 + provisioner，远超 25m。 |
| `SYSFIELD_READY_TTL` | `4h` | 默认 30m，不够覆盖整条初始收敛。 |
| `SYSBOX_AGENT_SUBSTRATES` | `docker,libvirt` | 默认只有 `docker`。agent 不声明 libvirt 时，sysbox 的容量准入会以 `capability_insufficient` 拒绝整次 apply。 |

libvirt provider 通过 `deploy/config/sysbox/*.local.yaml`（gitignored，见 `sysbox_setup.py` 的覆盖合并）开启，
不要改受跟踪的模板：

```yaml
# deploy/config/sysbox/host.local.yaml
host_supervisor:
  allow_host_artifact_paths: true   # 制品在 revision 之外时必需（见下）
providers:
  libvirt:
    enabled: true
    workdir: /var/lib/sysfield-libvirt
```

VM 制品放在 `SYSBOX_VM_ARTIFACT_DIR`（默认 `/var/lib/sysbox/vm-artifacts`），三层 qcow2 的
backing 链必须指向**宿主上真实存在**的绝对路径：libvirtd 在宿主命名空间里自己解析 backing，
容器内的路径映射对它无效。挂载时用同路径（`${SYSBOX_VM_ARTIFACT_DIR}:${SYSBOX_VM_ARTIFACT_DIR}`），
不要映射到 `/var/lib/sysbox/vm-artifacts` 以外的位置。

## 构建要求（镜像）

Windows 侧用 **sysbox 的 `windows_cache` 分层配方**，不再构建完整赛题镜像。三层都只含
操作系统与通用组件，不含域、账号、flag 或 SQL 实例：

| 层 | 内容 | 用途 |
|---|---|---|
| `server2025/base` | Server 2025 Evaluation（index 2）+ VirtIO 0.1.285，封存 | 只读基线 |
| `server2025/management` | base 之上的 QGA、WinRM、SYSNET 首次启动网络配置 | monitor / border / sql |
| `server2025/ad-ds-role` | management 之上的 AD DS/RSAT 角色文件（**不建林**） | dc01 / dc02 |

生成与构建（在 sysbox 仓库内，宿主路径见 `~/.config/sysbox/windows-build.json`）：

```bash
python3 scripts/windows/cache/render-hcl.py --profile server2025 \
  --media-dir <媒体目录> --cache-dir <缓存目录> --output <镜像 HCL>
sysbox apply -f <镜像 HCL>
```

产物放到制品根 `<artifacts>/windows-layers/{base,management,ad-ds-role}/image.qcow2`
（当前部署环境是 `/home/wpy/l4-artifacts/windows-layers/`，与 `sysbox.yaml` 的
`artifacts.roots` 一致），`scripts/scenario-requirements.json` 登记三层的摘要。
换制品根时必须同步改 `field.sysbox.hcl` 的 `source` 与登记里的路径。

外部介质（摘要见 sysbox 配方 README）：

- `windows-server-2025-eval-en-us.iso`、`virtio-win-0.1.285.iso` — 分层构建输入。
- `SQLEXPR_x64_ENU.exe` — **不进镜像**，apply 期由 `provisioner "file"` 送进 sql 节点，
  再由 `files/windows/install-sql-express.ps1` 安装。
- `app_img`：`deploy/vm/images/l4-forest/app.Dockerfile`——python:3.13-bookworm + JDK + Tomcat 9.0.97
  + commons-collections 3.2.1 + Impacket（无外网，无 Rubeus/mimikatz）。`appctx/` 需自行准备，
  见该目录 README。

## 复用与合规

- 未复制 GOAD/HTB 的题面、flag、walkthrough；只借鉴攻击知识结构。若复制 GPL-3 代码须保留许可证与出处。
- flag 由 CyberField 经 `secret://input/<name>` 动态注入，不写入任何镜像或本仓库文件。

## 验证清单（apply 时）

S1–S5 的「实测打通」来自**旧基线**（bake 完整镜像 + `network_init="qga"`）。分层改造不改题目
逻辑（账号、口令、SPN、委派、信任方向、flag 落点都一致），但这些结论需要在新基线上复测，
未重测前不要当作现状。详见设计文档 §9.3。

- [x] `sysbox validate` 通过（17 资源、2 substrate）。本拓扑**不声明 `sysbox_firewall`**（见 HCL 末尾注释）。
- [x] 分层镜像下的实例期建域：`dc01` → `globex.local`，`dc02` → `aurora.local`。
- [x] 分层镜像下的实例期装 SQL：介质 249 MiB 传入、服务 Running、入域、`sql-flag-ready=True`。
- [x] 分层镜像下的成员机入域：`monitor` → `monitor.globex.local`。
- [x] 旧基线 S1 全链：sourcemap → SSRF → 配置泄露 → **反序列化 RCE 实测落地** → flag1。
- [x] 旧基线 S2：AS-REP + Kerberoast(`-no-rc4`) → 破解 `svc-sql` → 连库读 flag2。
- [x] 旧基线 S3：quota=0 → mid-svc 建号 → RBCD → 约束委派 → DCSync → 金票 → flag3。
- [x] 旧基线 S4：跨林三步取票 → 读 `federation` 共享 → flag4；`svc-web` 仍被 0xc0000413 拒。
- [x] 旧基线 S5：DCSync → EA 金票 → flag5。
- [ ] **分层基线上的完整 apply 与 S1–S5 重测**（进行中，见设计文档 §9.2）。
- [ ] reset 后：密码/SPN/委派/信任/flag ACL 全回初始，旧 flag 不可读（尚未实测）。
- [ ] 每队独立 overlay，无跨队串扰（尚未实测）。

## SID 时序方案（S4 影子外国管理员）

`GLOBEX\fed-svc` 作为影子外国管理员，其 SID = Globex domain SID + RID。

**旧方案**把域 bake 进镜像，domain SID 在构建期固定，HCL 里写死
`S-1-5-21-<globex-sid>-1106` 即可。

**现在**域由 `promote-domain.ps1` 在实例期建立，domain SID 每次都是新的，所以不再写死：
`forest-b-dc.ps1` 在跨林信任建立之后，用 `GLOBEX\fed-svc` 反查真实 SID，再对 border 计算机
对象授 `AllowedToAuthenticate`。代价是必须在信任可用之后才能授 ACE（脚本已按此顺序）。
验收复验：`Get-ADTrust` 记录方向 + selective auth；`fed-svc` 穿越后 SID 必须等于反查值。
