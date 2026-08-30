# Provider 资源与分层

cyberfield 复用 sysbox 作为异构沙箱引擎（docker / firecracker / libvirt / network）。
两者职责边界清晰：**sysbox 是基础设施，负责「怎么把沙箱跑起来」并拥有引擎零件；
cyberfield 是业务，负责「要开哪些沙箱、为了什么比赛」并拥有赛题资产。**

## 边界

- **接口是 HCL 拓扑**：cyberfield 把赛题渲染成拓扑（声明几个 docker/firecracker/libvirt
  节点、用什么镜像、网络怎么连），交给 sysbox 落地。
- **接口之上（cyberfield）**：赛题、场景、竞赛、计分、选手接入。
- **接口之下（sysbox）**：VM/microvm/容器生命周期、网络、把镜像/内核/二进制落到磁盘、每台 VM 的工位。

sysbox 不知道「这是比赛」，它只知道「开 3 个 docker + 1 个 firecracker + 1 个 libvirt」。

## 目录分层

```
/var/lib/sysbox/              ← sysbox home（工位 + 配置）—— sysbox 标准默认
  state/                      # sysbox.yaml + agent-identity（cyberfield 渲染/生成）
  firecracker/  libvirt/      # workdir（每台 VM 的临时磁盘副本/overlay）
  workspaces/  runs/

/var/cache/sysbox/            ← sysbox cache（通用基础设施）—— sysbox 标准默认
  tools/firecracker           # firecracker 二进制
  artifacts/                  # 内核（运行时经 sysbox_kernel URL 下载）

/var/lib/cyberfield/          ← cyberfield 家（部署级资产）
  secrets/                    # 密钥（cyberfield-up 自动生成）

<git 仓库>/assets/scenarios/<赛题名>/   ← 赛题（自包含）
  docker/                     # 赛题 Dockerfile（进 git）
  images/                     # 赛题 rootfs/qcow2（.gitignore，build/下载生成）
  topology.hcl  initialization/  verification/  competition.yaml  scoring.yaml
```

原则：**赛题镜像跟赛题走（scenario 文件夹），/var 只放通用基础设施（二进制、内核、部署密钥）。**
Docker 镜像（OCI）不进 git 也不进 /var——在 topology.hcl 里写镜像名，运行时从 registry 拉。

## 裸机部署三步

### ① 装引擎（一次性，sysbox 的通用基础设施）

- 宿主机安装：Docker、KVM（`/dev/kvm`）、libvirt（`libvirtd` + `virsh` + `qemu-img`）、
  WireGuard（`/dev/net/tun`）。
- 把 firecracker 二进制放到 `/var/cache/sysbox/tools/firecracker`。
- 内核不用装，运行时经 HCL `sysbox_kernel` URL 下载到 `/var/cache/sysbox/artifacts/`。

### ② 备赛题（cyberfield 的赛题资产）

- 在 `assets/scenarios/<赛题名>/` 下建目录，写 `topology.hcl`、`scenario.yaml`、初始化/验证/计分。
- VM/microvm 赛题：把 rootfs/qcow2 放进 `images/`（`.gitignore`，可用 sysbox 的
  `prepare-fc-rootfs.sh` / `prepare-libvirt-cloud-image.sh` 生成）。
- docker 赛题：`topology.hcl` 里写 OCI 镜像名，运行时拉取。

### ③ 起环境（cyberfield-up 一键起）

- `cp deploy/compose/.env.example deploy/compose/.env && chmod 600 deploy/compose/.env`，
  填 `CYBERFIELD_DEPLOYMENT_ID`、`CYBERFIELD_INGRESS_ENDPOINT`、`CYBERFIELD_SYSBOX_URL`、
  `CYBERFIELD_SYSBOX_SOURCE_DIRECTORY`、`CYBERFIELD_HOME`。
- `sh scripts/cyberfield-up.sh`：自动生成密钥 → 渲染 sysbox 配置 → 起容器 → prereq 校验。

一句话：**引擎装一次、赛题随时加、`cyberfield-up` 一键起。**
