# Worker guest 制品

构建充当 E2E worker 宿主的 Firecracker guest：用户空间模板、内核和宿主管理网络。这里的脚本都以普通用户运行，不挂载宿主目录、不用特权容器、不改宿主内核；只有 `prepare-network.py` 需要运维用 sudo 执行。套件与测试布局见[E2E 测试地图](../../../tests/e2e/README.md#多宿主)。

制品存在不等于 readiness。guest 是否可用只由真实启动后的检查决定。

| 文件 | 用途 |
| --- | --- |
| `Dockerfile` | 用户空间：systemd、Docker 与 Compose 插件、WireGuard 工具、SSH、Python 与 PyYAML、`worker` 管理账号 |
| `assemble-rootfs.sh` | 把镜像导出为独立 ext4 模板并记录摘要 |
| `kernel-builder.Dockerfile` | 内核构建工具链镜像 |
| `kernel-worker.fragment` | worker 在基础 microVM 配置之上需要的内核选项 |
| `build-kernel.sh` | 无网络容器内构建内核，静态核查不通过则不产出 |
| `prepare-network.py` | 运维创建专用管理桥和 TAP；只新建，不接管或删除已有接口 |
| `sshd-worker.conf` | 仅密钥登录，仅允许 `worker` |

## 用户空间模板

```sh
docker build --network=host -t sysfield-worker-rootfs:<tag> deploy/test/worker-vm
deploy/test/worker-vm/assemble-rootfs.sh sysfield-worker-rootfs:<tag> <新目录> 4G
```

Ubuntu 基础镜像固定 digest，安装版本写入镜像内 `packages.tsv`。APT 源不是固定快照，结果不可位级复现，以 `manifest.json` 中的摘要为准。软件源使用中科大镜像并保留 Ubuntu 包签名校验；基础镜像没有 CA bundle，首次经 HTTP 签名源安装证书后切换到 HTTPS，没有使用 `trusted=yes`。本机默认构建网络访问镜像站超时，所以用 `--network=host`，它只影响构建期下载。

组装时排除 `docker create` 留下的 `/.dockerenv`。带着它，systemd 会把 guest 当作容器，根挂载不是共享的，Sysbox host-supervisor 的 rshared 挂载会失败。

模板不含任何身份：没有 SSH host key、machine-id、管理公钥、服务身份或比赛数据。`worker` 账号无密码，属于 docker 组并可免密 sudo，等同 root，只适用于一次性测试 guest。root 登录和密码登录关闭。iptables 使用发行版默认的 nft 后端，与 access 网关和 Sysbox 容器一致；guest 的 Docker 若改用 legacy 后端，其 FORWARD 默认丢弃会拦掉经网关进入环境的流量。

每个 guest 的根盘是模板的私有副本，启动前由 `tests/e2e/infrastructure/firecracker_host.py` 写入 hostname、machine-id、新的 SSH host key、本次运行的管理公钥和观测盘挂载项，并逐项回读核对。观测盘是独立的带卷标 ext4，挂载在 `/var/lib/sysfield/campaigns`，根目录有卷标识文件。

## 内核

```sh
deploy/test/worker-vm/build-kernel.sh <linux-x.y.z.tar.xz> <sha256> <基础配置> <新目录>
```

`<sha256>` 取自 kernel.org 的 `sha256sums.asc`。这只核对摘要，不是 OpenPGP 签名验证。构建后脚本用 `tests/e2e/infrastructure/kernel.py` 核查必需选项，并核查固定版 tracing policy 的每个 kprobe 目标都在 `System.map` 中；任一缺失即拒绝产出。Tetragon 在缺少任一目标时拒绝整份策略，而部分 hook 只在较新内核存在，无法靠配置补上。

guest 没有模块目录，所有选项必须编入内核。不要把宿主的 BTF 用于 guest。

### 内核版本的依据

| 版本 | 结果 |
| --- | --- |
| 5.10.245 | 不可用。缺 raw 表，Docker 29 无法在默认桥上运行容器；缺 `SECURITY_PATH` 等选项，固定版 Tetragon 拒绝整份策略；策略中的 `security_create_user_ns` 与 `sys_mount_setattr` 分别自 6.1 和 5.12 才存在，配置补不上 |
| 6.1.191、6.1.192 | 不可用。`ext4_mb_load_buddy_gfp` 改用 folio 接口后以 `IS_ERR` 判断失败，而 6.1 的 `__filemap_get_folio` 未命中时返回 `NULL`；buddy 页被回收后分配即空指针解引用。向 guest 加载 636 MB 镜像时实际触发，文件系统挂起 |
| 6.1.190 | 采用。上述 ext4 改动之前的最后一个版本，策略需要的 hook 都在 |

放宽 tracing policy 会改变规范观测内容，不作为选项。ext4 这类缺陷静态核查发现不了，所以就绪检查必须包含写入压力。Firecracker 对 6.1 的官方 guest 支持范围尚未对照其文档核对。

## 当前制品

制品不进仓库，以摘要标识；lab 描述文件按摘要核验。

| 制品 | SHA-256 |
| --- | --- |
| guest 模板 r5（`worker.ext4`） | `301a09adaf07185f00aca6e3d1a1332930c6c1cabee98dee509b898cabd1f98c` |
| 内核 6.1.190 `vmlinux`（源码包摘要 `8aa50daca0412a3d0a61a87af3744f39773d40b3132635fb7bc9be652cdb7b0c`） | `a71b70a579d33bebdfe25dc89f956ee94c888ed502bb3dc8b8fcf17528a83428` |

## 管理网络

`prepare-network.py` 创建 `sfw-br01` 和两个 TAP，地址段 `10.203.254.0/28`，TAP 属主为运行测试的用户。它不改物理接口、防火墙、NAT 或默认路由；同名接口已存在或地址段冲突时直接拒绝。guest 不设默认路由，只能到达管理网段。测试结束后接口由运维核对归属再删除，测试代码不删除它们。
