# Windows AD 域委派链（RBCD）

L3 / `libvirt` 题：双节点 Windows Server 2025 域（`arena.test`）。选手从低权域账号出发，
先经 Kerberoast 取得服务账号，再滥用该账号对机器账号的 RBCD 委派，落到成员机后读取域内共享的 flag。

## 拓扑

| 节点 | 角色 | 地址 | vCPU | 内存 |
| --- | --- | --- | --- | --- |
| `dc` | DC01，域控（`arena.test`） | 分配网段 `.10` | 4 | 6144 MiB |
| `member` | MEMBER01，域成员 | 分配网段 `.20` | 2 | 4096 MiB |

- 网段：`cidrsubnet("10.60.0.0/14", 10, var.team_index)`，每队一个 `/24`，网关 `.2`；
  `team_index` 由平台按队伍分配，HCL 里的 `47` 只是默认值。
- 总内存 10 GiB。宿主除内存外还需为两块 qcow2 预留磁盘。
- flag 由 `canary.yaml` 声明（`node: dc`，300 分），运行时按 assignment / generation 派生；
  bundle 内不含明文答案。

## 制品依赖（不进 bundle）

`sysbox/field.sysbox.hcl` 用 **带 SHA-256 摘要的 HTTP 地址**引用两块 qcow2：

| 资源 | 来源 | SHA-256 |
| --- | --- | --- |
| `server2025_ad_ds_role` | `http://127.0.0.1:41987/server2025-ad-ds-20261209.qcow2` | `68561a0d8e61a9ae84b6d321b80f3405025ab6b235575b3784b79f5eb77cd99b` |
| `server2025_management` | `http://127.0.0.1:41987/server2025-member-20261209.qcow2` | `6dfba118ff54ebcd8e576c3adfd96e0683224841ec92ebc5f4c9b9039f0c9983` |

为什么不是本地路径：Sysbox 在可移植（agent/远程）模式下拒绝宿主绝对路径，只接受
「revision 内相对文件」或「带摘要的 HTTP(S) URL」；bundle 上传上限也放不下 4 GiB 镜像，
所以只能用摘要固定的 URL。

因此每台 worker 需要同时满足：

1. 两块 qcow2 位于 `/var/lib/sysbox/vm-artifacts/`，SHA-256 与上表一致；
2. 该目录通过 `127.0.0.1:41987` 对 Sysbox agent 可读：启动时叠加
   `deploy/optional/vm/compose.vm-artifacts.yml`（见 [VM 部署说明](../../../../deploy/optional/vm/README.md)）。
   端口或路径变化时，HCL、清单与该 overlay 必须一起改。

镜像由 Windows 镜像配方线（`feat/ybh-windows-image-recipes`）产出。

## 导入与预检

```sh
# 只发布 bundle，不做宿主检查
./sysfield scenario import --dir campaigns/scenarios/test/L3-windows-ad-rbcd

# 在 Sysbox 执行宿主上做只读制品预检（需要 docker、libvirt、/dev/kvm）
SYSFIELD_PREFLIGHT_HOST=local ./sysfield scenario preflight --dir campaigns/scenarios/test/L3-windows-ad-rbcd
```

`scripts/scenario-requirements.json` 的 `test/L3-windows-ad-rbcd` 条目登记了上面两块 qcow2 的
宿主路径与摘要（预检按本地文件核对；Sysbox 运行时按 HCL 的 URL 拉取）。
**改动任一 `sysbox/*.hcl` 后必须同步更新该条目的 `hcl_sha256`**，否则 preflight 会以
“HCL changed” 拒绝。

## 验收状态

- 2026-11-29：旧布局（`http://127.0.0.1:41987` 指向私有缓存目录）在隔离验收节点通过，
  当时 HCL 摘要是 `9d8e5a2c73142e576e74af1d6af4afafff02b7b3c88595f8cfa52baf338de60f`，
  Sysbox revision `c4cf7cd0dbde8966982b39b6ad382b9d129ae86444de5fab80b76eda7eceb329`。
- 2026-11-30：改为“worker 规范制品目录 + 本地端点”的摘要固定 URL（当前 HCL
  `34dbea14d0349ae113c23e1449d9cbc23f6dadb75445d848fae7616f721efc7d`），在同一节点完整重跑：
  - 预检：2 个制品通过，libvirt/KVM 通过；
  - Apply：109 分钟到 `ready`（generation 0），DC `445/5985/53/88`、成员机 `445/5985` 可达；
  - 选手接入：WireGuard 握手成功，隧道内 DC/成员机端口全部可达；
  - Reset：generation 0 → 1，107 分钟重建并 `ready`；旧 profile 失效，新代握手与端口通过；
  - 清理：归档 Destroy 成功，assignment `gone`、`cleanup_state=complete`，资源归零。
  证据见工作区 `outputs/sysfield-rbcd-recheck-20261130/` 与 `outputs/acceptance-checkpoint.json`。
- 踩过的坑：同一 bundle 若把 `source` 写成宿主绝对路径，portable 模式会在 Apply 阶段直接失败
  （`remote artifact cannot use host absolute path`），不要照抄只做过静态集成的题。
- 跨节点可用性仍取决于每台 worker 的制品落盘与 `127.0.0.1:41987` 服务；未逐节点验证前，
  不要假设它在任意 worker 上可用。
