---
title: 分布式部署
description: 一台控制面加若干台 worker 的最短路径，以及三机部署的逐项说明与检查表。
---

# 分布式部署

这页只给**最短路径**，每一步一条命令；原理、环境文件逐项说明和排障见下半部分的[三机部署详解](#三机部署详解1-台控制面--2-台-worker)与[多宿主运行](../concepts/workers-and-placement.md)。命令都来自 `./sysfield`，不需要手抄令牌。

> 状态：各条命令分别有单元测试。真实多机验证目前只有：完整弹性 E2E（`make e2e-multihost-elastic`，空车队启动、`worker init`/`up`/`add`、运行中扩容）于 2026-11-24 通过一次（第 8 次运行），快速套件（`make e2e-multihost-failover`）通过一次；检测发布步骤约 12 次运行中出现过 4 次原因未明的间歇失败，最近 5 次没有复现，不能据此说它已稳定。`worker bundle`、`worker init`/`up`/`preflight`、观测默认开启（#166、#167）与 `./sysfield init`（#168）已合入 `dev`；E2E 与本页流程对齐的工作尚未合入。第一次按本页部署时，请把 `worker preflight` 与 `doctor` 的输出当作验收。详见[路线图](../project/roadmap.md)。

## 你需要的

| 机器 | 需要 |
| --- | --- |
| 每台 worker | Docker 与 Compose 插件、Python 3 与 PyYAML、时间同步；**不需要仓库 checkout**，只要控制面用 `./sysfield worker bundle --control-url … --output …` 打出的包（解压到固定目录）；包里的 `release.json` 记录 Sysbox、后端、观测源镜像，缺的镜像由 `worker up` 拉取；专用观测盘（挂载与卷标文件，这是 `init` 唯一不能代办的事，不要观测时用 `--no-observe`）；参赛者能访问它的 WireGuard 端口 |
| 控制面 | Docker 与 Compose、Python 3 与 PyYAML、**GNU make**（`./sysfield up`、`deploy`、`health`、`config-check` 等运维命令由 Makefile 实现）、仓库 checkout、后端与 web 镜像；能访问每台 worker 的管理地址。**没有出站网络的机器**把镜像 `docker load` 进来后用 `./sysfield up --offline`（只用本机镜像，不构建不拉取） |
| 两者之间 | 一张管理网络；worker 的 Sysbox API 只发布在管理地址上，不对参赛者开放 |

## 1. 控制面先启动（没有 worker 也可以）

```sh
# 生成 .env：随机密钥、数据目录、公开地址、镜像；PROFILES 为空、SYSFIELD_WORKER_REGISTRY=database 已写好
./sysfield init --mode control --origin https://match.example.edu --data-dir /data/sysfield/sysfield-match \
  --image <SYSFIELD_IMAGE> --web-image <SYSFIELD_WEB_IMAGE>
./sysfield config-check && ./sysfield up && ./sysfield health
```

`SYSFIELD_WORKER_REGISTRY=database` 表示 worker 登记只在数据库里，控制面以“没有 worker”的状态启动：此时不会创建任何环境，队伍的环境等第一台 worker 加入后自动放置。用 `SYSFIELD_AUTH_ORIGIN` 打开管理端，用管理员登录一次，下面的命令要用这个管理员。

## 2. 每台 worker：安装、启动、加入

`worker add --admin` 用的管理员必须已经登录过一次管理端（见上一节）。赛题镜像要事先拉到**每一台** worker 上，`./sysfield scenario preflight` 会检查（见[第 4.1 节](#41-在每台-worker-预检)）。

```sh
# 控制面上：生成 worker 包，复制到 worker 并解压到固定目录（worker 不需要仓库）
./sysfield worker bundle --control-url http://<控制面管理地址>:39882 --output /tmp/sysfield-worker.tgz

# 在 worker 上，解压目录里：生成秘密、worker.env 和 join 文件（只生成，不启动任何东西）
# 后端镜像、Sysbox 镜像、观测源镜像和 gateway 地址都来自包里的 release.json；观测和 SLA 探测默认随 worker 启动，
# 所以只需要说本机独有的东西：管理地址和观测盘卷标识（不要观测就改用 --no-observe）
./sysfield worker init worker-01 \
  --advertise <本机管理地址> --endpoint <参赛者可达的本机地址> \
  --obs-volume-id <观测盘卷标识>

# （可选）只读体检：Docker、Compose、时间同步、镜像是否齐全、worker.env 与 release.json 是否一致
./sysfield worker preflight --env-file worker.env

# 启动这台 worker 自己的 Sysbox 与服务（一条命令；缺的镜像先拉取，检查不过就在写任何东西之前停下）
./sysfield worker up --env-file worker.env

# 控制面上：加入。join 文件里有令牌（不要贴进对话、工单或仓库），经标准输入传过来，令牌不落控制面的磁盘
ssh <worker> cat <解压目录>/worker.join.json | ./sysfield worker add --from - --admin <管理员的邮箱或用户 ID>
# 另一种：先把文件复制到控制面，再 ./sysfield worker add --from worker.join.json --admin <管理员>（用完删除该文件）
./sysfield worker list --admin <管理员>
./sysfield doctor
```

- `worker-01` 必须等于它的 `SYSBOX_AGENT_ID`。`init` 写出 `worker.env` 和 `worker.join.json`（都是 0600，join 文件里有令牌，不会被打印），重复运行会保留已有秘密。
- `worker up` 依次做只读检查、准备签名配置、启动 Sysbox 数据库与 API、注册身份、启动其余服务。每一步都可重复：失败后修好原因再运行一次即可接着做，已有身份不会被覆盖；检查发现冲突时，在写任何东西之前就停下。
- `worker add` 先探测：这台 worker 的 Sysbox 是否以该名字应答、接入网关、观测读端、子网库存是否可达，**不通过就不登记**。通过后登记为 `pending`，把仍可能创建环境的赛题回填过去并核对，再激活。它不重启任何服务，运行中的 `api` 与 `gateway` 几秒内开始使用它。
- 每多一台 worker 就重复这一节，名字不同；第一台和以后任何一台用同一套命令。

## 3. 导入赛题、开赛

```sh
export SYSFIELD_API_URL=http://127.0.0.1:39880 SYSFIELD_COOKIE_FILE=<管理员会话 cookie，不提交仓库>
./sysfield scenario import --all
```

然后在管理端建赛、导入队伍、`commit`、`open`，见下文[第 5 节](#5-建赛与开赛)。赛题导入会发布到每一台已登记的 worker；之后加入的 worker 由 `worker add` 回填。

## 4. 检测与评分（按需，每场比赛一套）

```sh
./sysfield detector up <比赛 ID> --admin <已批准管理员的邮箱> --image sysfield-detector:<tag> \
  --platform-url http://<控制面地址>:39880 --gateway-url http://<控制面地址>:39882
# 管理端：比赛成绩页把 B 榜发布方设为 scorer
./sysfield detector status <比赛 ID>
./sysfield detector publish <比赛 ID> --confirm <比赛 ID>
```

## 5. 之后加一台 worker

和第 2 节完全一样：在新 worker 上 `worker init` 与 `worker up`，在控制面 `worker add`，最后 `./sysfield doctor`。没有别的步骤，也不需要重启服务或重新导入赛题。

旧实例（靠四个环境变量登记 worker、没有设 `SYSFIELD_WORKER_REGISTRY`）先用 `./sysfield worker import --admin <管理员>` 一次性迁移，见下文“旧实例：从环境变量迁移”。`import` 只是迁移工具，新部署用不到。

## 仍然手动的

- B 榜发布方 `scorer` 需要管理员在管理端设置。
- 观测盘的挂载与卷标文件由你准备，见 [3.4](#34-启用观测服务)。
- 控制面 `.env` 的密钥由 `./sysfield init` 生成；OIDC 模式的 client 信息和 `SYSFIELD_GATEWAY_HOST_ADDR` 等地址仍需自己填。首个管理员的初始密码在 `.env` 的 `LOCAL_ADMIN_PASSWORD`，首次登录后删除。

## 三机部署详解（1 台控制面 + 2 台 worker）

本文是把 sysfield-match 部署到三台 Linux 服务器的操作顺序。目标形态是：

```
控制平面（一台）                          worker-01 / worker-02（各一台）
sysfield-match、PostgreSQL、web、gateway 每台一套完整 Sysbox：状态库、API、
不运行 Sysbox，不承载赛题环境             host-supervisor、agent、access、观测链路
```

每个环境只落在一台 worker 上，控制面在第一次 Apply 前记录放置，之后不再迁移。worker 之间不需要互通；控制面通过管理网络访问 worker。详细职责与不变量见[架构](../concepts/architecture.md)、[边界](../concepts/boundaries.md)和[多宿主运行](../concepts/workers-and-placement.md)。

### 1. 准备

#### 1.1 三台机器


| 角色           | 建议配置                            | 必须有的东西                                                         |
| ------------ | ------------------------------- | -------------------------------------------------------------- |
| 控制平面         | 4–8 vCPU、8–16 GiB、100 GiB+      | Docker/Compose、Python 3 + PyYAML、仓库 checkout、独立数据目录            |
| worker-01/02 | 按赛题最坏装箱准备；每台至少能同时容纳可能落到它上面的全部环境 | Docker/Compose、Python 3 + PyYAML、WireGuard、独立数据目录；worker 包（`worker bundle` 生成，解压到固定目录，不需要仓库 checkout）；需要观测时另有专用观测盘（挂载与卷标由你准备，`worker init` 不能代办） |


三台机器需要时间同步（NTP）。控制面与 worker 之间开放管理网络；worker 的 WireGuard 端口要对参赛者可达；worker 的 Sysbox API、接入控制口、子网库存和观测只读端口只开给控制面，不能暴露给参赛者。

#### 1.2 镜像

控制面只需要 `SYSFIELD_IMAGE` 和 `SYSFIELD_WEB_IMAGE`；每台 worker 还需要自己的 Sysbox 镜像和（启用观测时）固定版本的观测源镜像：

- `SYSFIELD_IMAGE`：控制面和 worker 共用的后端发布镜像；
- `SYSFIELD_WEB_IMAGE`：仅控制面使用的前端镜像；
- `SYSBOX_IMAGE`：worker 上 Sysbox API、host-supervisor、agent 共用的镜像；
- `SYSFIELD_TETRAGON_IMAGE`：worker 的观测服务使用的固定版本观测源镜像（`worker bundle` 写进 `release.json`）；
- 赛题声明的 OCI 镜像、kernel/rootfs 等制品（需要时预载到 worker）。

控制面构建或取得 `SYSFIELD_IMAGE` 后，把它推到 worker 能访问的 registry，或 `docker save`/`docker load` 到两台 worker。worker 不要从控制面的 Compose 项目里“借用”镜像。

### 2. 先启动两台 worker

新部署（`SYSFIELD_WORKER_REGISTRY=database`）里控制面可以在没有 worker 时启动，worker 之后随时用 `worker add` 加入，先后顺序不限；本节按“先把 worker 备好”的顺序写。仍用四个环境变量登记 worker 的旧实例，控制面启动时会逐个核对清单，worker 不可达就拒绝启动，必须先起 worker（见[旧实例迁移](#旧实例从环境变量迁移)）。

#### 2.1 生成并分发 worker 包

在控制面的仓库根执行 `./sysfield worker bundle --control-url http://<控制面管理地址>:39882 --output <新文件>`（输出文件必须不存在），把包复制到每台 worker 并解压到固定目录，例如 `/opt/sysfield-worker`。worker 不需要仓库 checkout。

#### 2.2 worker 环境文件

每台 worker 的私有 `worker.env`（0600，值不要复用）由 `worker init` 生成，一般不需要手写。下面以 worker-01 为例列出它写入的变量，便于核对和排障：

```dotenv
SYSFIELD_NODE_ROLE=worker
COMPOSE_PROJECT_NAME=sysfield-worker-01
SYSFIELD_DATA_DIR=/var/lib/sysfield-worker
SYSFIELD_IMAGE=<与控制面相同的镜像>

SYSBOX_IMAGE=<已验证的 Sysbox 镜像>
SYSBOX_AGENT_ID=worker-01
SYSBOX_API_TOKEN=<本 worker 专用>
SYSBOX_POSTGRES_PASSWORD=<本 worker 专用>
SYSBOX_API_HOST_ADDR=<worker-01 管理地址>
SYSBOX_AGENT_API=http://<worker-01 管理地址>:39876

SYSFIELD_WG_CONTROL_TOKEN=<本 worker 专用，至少 32 字符>
SYSFIELD_WG_PRIVATE_KEY=<openssl rand -hex 32>
SYSFIELD_WG_ENDPOINT=<参赛者可达的 worker-01 地址>:39820
SYSFIELD_WG_LISTEN_ADDR=<worker-01 管理地址>:39881
SYSFIELD_INVENTORY_HOST_ADDR=<worker-01 管理地址>
# SLA 探测（blackbox）每台 worker 都运行，只监听管理地址
SYSFIELD_BLACKBOX_HOST_ADDR=<worker-01 管理地址>

# 观测默认开启（init 带 --obs-volume-id 时写入；--no-observe 时不写这几行，改写 PROFILES=access）
SYSFIELD_TETRAGON_IMAGE=<固定版本观测源镜像>
SYSFIELD_OBS_VOLUME_ID=<worker-01 观测盘卷标识>
SYSFIELD_OBSERVATION_LINK_TOKEN=<本 worker 专用，至少 32 字符>
SYSFIELD_OBSERVATION_LINK_HOST_ADDR=<worker-01 管理地址>
SYSFIELD_OBSERVATION_INGEST_URL=http://<控制面管理地址>:39882/internal/observation-ingest
```

worker-02 在自己的主机上另跑一次 `worker init worker-02 …`，得到各自独立的秘密、地址和观测盘卷标识。`SYSBOX_AGENT_ID` 必须与登记在控制面的 worker 名一致。不要在三台机器之间共享 Sysbox 签名密钥、数据库或 agent 注册。

`init` 默认启用观测：要求 `--obs-volume-id`，不写 `PROFILES`（缺省值是 `access observe`，worker 会启动 Tetragon、`observation-consumer` 和 `observation-reader`）；观测源镜像和 gateway 地址取自包里的 `release.json`，链路令牌由 `init` 生成。不需要观测的 worker 用 `init --no-observe`，它会写 `PROFILES=access`。SLA 探测（`blackbox`）不属于观测，任何 worker 都会启动，`init` 总是写 `SYSFIELD_BLACKBOX_HOST_ADDR`，join 文件总是带 `sla`。`init` 不能代办的是专用观测盘与卷标文件，见 3.4。

#### 2.3 初始化每台 worker

在 worker 的解压目录执行：

```sh
./sysfield worker up --env-file worker.env
```

`worker up` 先核对镜像（缺的先拉取，`--no-pull` 时缺镜像直接报错），再按顺序做：只读检查（有冲突就在写任何东西前停下）、`prepare`、启动 `sysbox-postgres` 与 `sysbox-api`、`enroll`、再检查、`up -d --pull never` 启动其余服务。每步幂等，失败后修好再运行即可。想先看结果而不改任何东西，用只读的 `./sysfield worker preflight --env-file worker.env`（Docker、Compose、时间同步、镜像、`worker.env` 与 `release.json` 是否一致），再 `worker up`。

下面的手动步骤只用于排障时逐步执行，平时不需要：

```sh
./sysfield sysbox check --env-file worker.env     # 只读，先看冲突
./sysfield sysbox prepare --env-file worker.env
./sysfield compose --env-file worker.env -- up -d sysbox-postgres sysbox-api
./sysfield sysbox enroll --env-file worker.env
./sysfield compose --env-file worker.env -- up -d --pull never
```

`prepare`/`enroll` 会写本机的 Sysbox 身份；已有完整身份时不要用重装来“修复”，先按[部署指南](single-host.md#新版-sysbox-首次初始化)核对。两台 worker 都完成后，分别在各自机器上确认 Sysbox API 健康，再进入控制面。

### 3. 控制平面

#### 3.1 实例配置

控制面 `.env` 由第 1 节的 `./sysfield init --mode control …` 生成：密钥随机、数据目录、公开地址（`SYSFIELD_AUTH_ORIGIN`）、镜像、`PROFILES=`、`SYSFIELD_WORKER_REGISTRY=database` 都已写好，不需要再手填。`init` 之后仍要你处理的只有：

```dotenv
# worker 可达的控制面管理地址与端口
SYSFIELD_GATEWAY_HOST_ADDR=<控制面管理地址>
SYSFIELD_GATEWAY_HOST_PORT=39882
# 认证模式为 oidc 时还要填 client 等 OIDC 字段；本指南用 local
# 首个管理员的初始密码在 LOCAL_ADMIN_PASSWORD（init 生成），首次登录后删除
```

手写 `.env` 时可 `cp .env.example .env && chmod 600 .env` 后逐项填写。

`PROFILES=` 表示纯控制面：不启动本机 Sysbox、`access`，也不启动本机 Tetragon 和 `observation-consumer`。`gateway`、`loki`、`grafana` 不受 profile 控制，仍会启动；worker 的观测由各 worker 的 `observe` 服务经 `gateway` 写入口进入在线视图。因此控制面不需要 `SYSFIELD_TETRAGON_IMAGE` 或观测盘，这些只在 worker 上。如果控制面自己也要承载环境，改成 `PROFILES=access observe`，并把本机 Sysbox 也写成第三个 worker；本指南不采用这种形态。`SYSFIELD_OBSERVATION_EXPECTED` 由实例解析器按 profile 推导，不要手工设置。

#### 3.2 启动与检查

```sh
./sysfield config-check
./sysfield up
./sysfield health
```

**不要在纯控制面上执行 `./sysfield sysbox bootstrap`**：它会初始化本机的 Sysbox 身份；三机形态的控制面没有本地 Sysbox。控制面只需要 `./sysfield config-check && ./sysfield up && ./sysfield health`。

`./sysfield health` 通过后，用 `SYSFIELD_AUTH_ORIGIN` 打开管理端并登录。首次登录应看到比赛、队伍、赛题和运行状态。此时还没有 worker，不会创建任何环境；队伍的环境会等到第一台 worker 加入后再放置。

控制面启动时不要求有 worker。worker 加入之后控制面不需要重启，见下一节。此前导入的赛题不会自动出现在新 worker 上，`worker add` 会把仍可能创建环境的赛题回填过去。

#### 3.3 worker 是如何加入控制面的

Sysbox 没有“主动注册到控制面”的流程。`./sysfield sysbox enroll` 只在 worker 本机完成 Sysbox 的 host/agent 身份注册，不会通知控制面；worker 也不会向控制面发现或拉取配置。加入是控制面侧的一次登记，登记信息保存在数据库里（令牌加密），所有 worker 都用同一条命令，第一台和第十台没有区别：

加入是控制面侧的一次登记，每台 worker 的步骤相同：在 worker 上 `worker init` 与 `worker up`，把 `worker.join.json` 安全交给控制面主机（不要贴进对话、工单或仓库），在控制面 `worker add`。命令和参数见本页开头的[第 2 节](#2-每台-worker安装启动加入)。补充几点行为：

- `--admin` 是已批准的管理员，改动记在其名下；管理员要先登录过一次管理端。数据库模式下 `worker add`、`list`、`cordon`、`uncordon`、`capacity`、`retire` 都需要 `--admin`；`cordon`、`uncordon`、`capacity`、`retire` 还需要 `--reason`（随改动保存）。
- `worker add` 先从控制面主机探测这台 worker（Sysbox 是否以这个名字应答、接入网关、观测读端和子网库存是否可达），**探测不通过就不登记**。通过后登记为 `pending`（不放环境、不被读取），把仍可能创建环境的赛题 revision 回填到这台 worker 并逐项核对摘要，全部到位才激活为 `active`。回填默认读 `campaigns/scenarios` 的 `prod` 与 `test`，可用 `--scenarios` 指定目录（可重复）。可重复运行：已经是 `pending` 的会接着做。
- 命令**不会重启任何服务**：运行中的 `api` 与 `gateway` 每 5 秒比较一次登记的版本，看到变化就自己更新；**激活后几秒内**才会开始向这台 worker 放置，等待放置的环境会自动落到它上面。
- 验证：`./sysfield worker list --admin <管理员>`（不显示令牌）看到它是 `active`，`./sysfield doctor` 无 `FAIL`。

其他命令：`worker cordon NAME` / `uncordon NAME` 停止或恢复向它放置新环境；`worker capacity NAME N` 设置环境数上限（0 表示只由 worker 自己准入）；`worker retire NAME --admin … --reason …` 永久退役（须先 cordon 并等环境释放，同名不能再用）。这些改动同样对运行中的服务即时生效。

##### 旧实例：从环境变量迁移

早先部署的实例用四个环境变量（`SYSFIELD_SYSBOX_WORKERS_JSON`、`SYSFIELD_GATEWAYS_JSON`、`SYSFIELD_SUBNET_INVENTORY_URLS`、`SYSFIELD_OBSERVATION_WORKERS_JSON`）登记 worker。这类实例不设 `SYSFIELD_WORKER_REGISTRY`，用 `./sysfield worker import --admin <管理员>` 一次性把它们搬进数据库，然后重建一次 `api` 与 `gateway`、删掉那四个变量，此后与新部署相同。`import` 只是迁移工具，新部署不需要它。

#### 3.4 启用观测服务

观测不是只填一个令牌就会工作。每台 worker 需要自己的专用观测盘（`worker init` 默认启用 `observe`，但不能代办挂载与卷标）；控制面需要登记每台 worker 的只读链路。按以下顺序做：

1. **每台 worker 准备观测盘。** 将独立文件系统直接挂载到 `${SYSFIELD_DATA_DIR}/campaigns`（本指南是 `/var/lib/sysfield-worker/campaigns`，生产服务一般是挂载在 `/data/sysfield-worker/campaigns`下），不能用系统盘目录、tmpfs、ramfs 或 overlay 代替。挂载后创建卷标：
   ```sh
    findmnt -no SOURCE,FSTYPE,TARGET /var/lib/sysfield-worker/campaigns
    printf %s '<worker-01-observation-volume>' | sudo tee /var/lib/sysfield-worker/campaigns/.sysfield-observation-volume
   ```

    卷标内容必须与 `worker init --obs-volume-id` 的值（即 worker.env 的 `SYSFIELD_OBS_VOLUME_ID`）完全一致；空卷标或错误文件系统会让观测源拒绝启动。已有归档的路径先停写、备份、迁移并核对，不能直接覆盖。
2. **`worker init` 带上卷标识。** 观测默认开启：`worker init <名字> … --obs-volume-id <与卷标文件相同的内容>` 已经写好 `SYSFIELD_TETRAGON_IMAGE`、`SYSFIELD_OBS_VOLUME_ID`、本 worker 专用的 `SYSFIELD_OBSERVATION_LINK_TOKEN`、`SYSFIELD_OBSERVATION_LINK_HOST_ADDR` 和指向控制面 gateway 的 `SYSFIELD_OBSERVATION_INGEST_URL`（观测源镜像和 gateway 地址来自包里的 `release.json`），不写 `PROFILES`，不需要手改 `worker.env`。然后 `./sysfield worker up --env-file worker.env`。确认 `tetragon`、`observation-consumer`、`observation-reader` 都在运行；源健康、磁盘门禁与配额口径见[观测与证据](../concepts/observation.md)。

3. **控制面登记读端与写入口。** 控制面 `.env` 的 `SYSFIELD_GATEWAY_HOST_ADDR` 必须是 worker 可达的管理地址（本指南为控制面管理地址:39882）。读端（`http://<worker 管理地址>:39883` 与该 worker 的 `SYSFIELD_OBSERVATION_LINK_TOKEN`）已经在 join 文件的 `observation` 字段里，由 `worker add` 登记，不需要再写环境变量；令牌每台 worker 独立。仍用 `SYSFIELD_OBSERVATION_WORKERS_JSON` 的旧实例，先 `worker import` 迁移，再确认令牌与 worker 一致。
4. **端到端验证。** 新建并激活一个 Docker 节点的 Assignment，产生实际事件；确认事件写入该 worker 的 `${SYSFIELD_DATA_DIR}/campaigns/observations/<topology>/`，并能通过有观测授权的蓝队或管理员查询/导出读到同一批事件。纯控制面的观测健康只反映本机（`SYSFIELD_OBSERVATION_EXPECTED=false`），不能拿它判断 worker 的 Tetragon 是否 ready；worker 的源状态要看该 worker 的 Tetragon 健康与日志。
5. **范围。** worker 上的 Tetragon 采集的是 worker 宿主内核上的 Docker 节点；VM/Firecracker 节点需要在 guest 内采集，不能用宿主 Tetragon 代替。观测盘、卷标、配额和故障口径以[观测与证据](../concepts/observation.md)为准。

观测链路断开时，worker 的规范归档仍可能已经写入本地，但控制面的在线视图会缺数据；不要把它当成“没有事件”，先修链路或从该 worker 导出。

### 4. 赛题：镜像、预检、导入

观测盘必须挂载在 `${SYSFIELD_DATA_DIR}/campaigns`（默认 `/var/lib/sysfield-worker/campaigns`）。挂到别处时采集门禁不会写任何归档，也不报错；`worker preflight` 与 `worker up` 的第一步现在会核对挂载点与 `.sysfield-observation-volume` 卷标识，不匹配就直接失败并指出期望路径。
多机部署下 `campaign up` 不做本机制品预检（控制面没有 Sysbox 与赛题镜像），它会跳过并打印说明；这不是验收，只是把检查放回真正运行环境的机器。

#### 4.1 在每台 worker 预检

赛题最终可能落到任一 worker，所以每台 worker 都要能取得并检查它声明的制品。把赛题目录以只读方式放到 worker 上（例如 `/opt/sysfield-scenarios/<name>`），然后：

```sh
SYSFIELD_PREFLIGHT_HOST=local ./sysfield scenario preflight --dir /opt/sysfield-scenarios/<name>
```

预检会核对 HCL 的 SHA-256、镜像架构/固定摘要、kernel/rootfs 摘要；缺失镜像先按赛题的 `build/images.json` 或 `./sysfield scenario images` 准备。tag-only 镜像可以通过，但会标为不可复现。

#### 4.2 导入到控制面

导入方式同前文第 3 节：管理员界面直接导入 bundle，或 CLI（`./sysfield scenario import --all` / `--dir /path/to/<bundle>`，需要 `SYSFIELD_API_URL` 与 `SYSFIELD_COOKIE_FILE`）。导入会把 revision 发布到**每个**已登记的 worker，并要求返回同一内容摘要；任一 worker 不可达则导入失败。重复导入相同内容返回同一个 revision。

### 5. 建赛与开赛

推荐用管理端完成，尤其是多 worker 场景。顺序是：

1. **创建比赛**：填写名称、`offensive`/`adversarial`、信息披露档位、时间窗、并行环境上限和重置策略。
2. **添加赛题**：从已导入的 revision 中选择；至少一道。
3. **添加队伍**：至少一支；每支队伍获得一次性邀请。`offensive` 会自动创建红队 Match 和按赛题顺序排列的 Assignment；`adversarial` 必须显式配置红蓝配对。
4. **确认（commit）**：冻结模式、时间窗、赛题清单和计分策略，不启动资源。
5. **开赛（open）**：进入 `open` 后才允许运行时创建；红队首次登录/激活时才启动环境。

如果使用 `campaigns/campaign.example.yaml` 和 CLI：

```sh
./sysfield campaign up -f campaigns/campaign.example.yaml
```

`campaign up` 会在当前机器的本地 Docker daemon 上执行赛题预检，然后发布、建赛、登记、开赛并等待 ready。**多 worker 时它只检查当前这台机器，不能替代每台 worker 的预检**；因此三机部署建议先在每台 worker 跑 `scenario preflight`，再用管理端分步建赛/开赛。CLI 适合单机或已经确认所有 worker 制品一致的环境。

开赛后检查：

- 管理端每个 Assignment 的 `phase`/`outcome`；
- 选手首次激活后环境是否 `ready`；
- 运行视图的 worker、generation、诊断和错误码；
- 若出现 `placement_unavailable` 或 `worker_admission_refused`，先查 worker 容量/可达性，不要改 payload 或换 worker。

### 6. 参赛者、蓝队与 B 榜

- 队伍用一次性邀请激活，换取长期 token；下载接入包时控制面按放置记录选择对应 worker 的接入网关。
- 蓝队按 Match 的 observation 授权读取/导出；观测前端和导出都必须绑定当前 assignment generation。
- B 榜启用与发布方配置在管理端完成，检测与评分的部署见下一节。

#### 6.1 检测与评分（每场比赛一套，部署在控制节点）

检测服务（detection）和评分服务（scorer）绑定一场比赛，独立于主 compose 项目运行，各自只拿自己的密钥。完整变量、密钥文件和固定值见[检测 Docker 部署](../../deploy/detector/README.md)，行为与限制见[检测指南](../concepts/detection.md)。

在控制节点用一条命令完成，命令与顺序见前文[第 4 节](#4-检测与评分按需每场比赛一套)；变量含义和手工等价做法见[检测 Docker 部署](../../deploy/detector/README.md)。补充：

- 先 `./sysfield detector up <比赛 ID> --admin <管理员> --dry-run` 看它要做什么。命令用一次性容器签发 `detector` 与 `scorer` 两张凭据，令牌直接写进密钥文件，不需要在管理页签发。
- B 榜发布方在管理端设置：比赛成绩页把 `publisher` 设为 `scorer`，`accept_until` 不早于比赛关闭。配置可再次修改，但不能删除。
- `./sysfield detector status <比赛 ID>` 显示评分报告摘要；每个目标状态是 `preview`、没有错误时，平台上没有任何扣分指令。
- `detector publish <比赛 ID> --confirm <比赛 ID>` 只在报告新鲜、没有错误、有目标时才会切换。发布可纠正：用更高版本重发，可降为 0。

注意：主密钥 `SYSFIELD_MASTER_KEY` 也派生 gateway 的游标签名密钥，比赛期间不要轮换（见[部署与配置](../guides/deploy.md)）。

### 7. 日常运维与下线

```sh
./sysfield status
./sysfield health
```

- **worker 容量**：`worker capacity` 限制环境数；`worker cordon` 停止新放置，已有环境清理完再 `worker retire`（退役后同名不能再用）。不要绕过这些命令直接改数据库。
- **归档/清理**：先归档比赛，等待清理完成；未释放资源仍占用 worker 名额。
- **备份**：控制面数据库、`SYSFIELD_DATA_DIR`、WireGuard/观测身份和 worker 状态卷分别备份；详见[运维](../guides/backup-restore.md#备份与恢复)。
- **升级**：先升级 worker 的 Sysbox 与 worker 栈，再升级控制面；升级前阅读[部署指南](../guides/upgrade.md#升级与回滚)和当前[变更记录](../project/changelog.md)。升级未演练前不要直接用于线上比赛。
- **观测**：Tetragon 是唯一写 canonical 归档的组件；worker 的观测盘和 ingest 地址不通时，先修链路，不要把缺失证据当成空归档。

### 8. 常见问题


| 现象                | 先查                                                                                                                                                                              |
| ----------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 控制面 API 启动即失败     | 数据库登记读不开（`SYSFIELD_MASTER_KEY` 与数据库不匹配）；旧实例的 worker 清单里是否有不可达项；管理网络、`SYSBOX_API_TOKEN`、worker Sysbox 健康；worker 名是否等于该 worker 的 `SYSBOX_AGENT_ID`                                                                             |
| 导入失败              | 是否有一台 worker 不可达；新 worker 是否缺少此前的 revision                                                                                                                                      |
| 环境一直等待            | worker 是否 `cordoned`/满容量；运行视图是 `placement_unavailable` 还是 `worker_admission_refused`；不要换 worker                                                                                 |
| 赛题镜像缺失            | 在目标 worker 上跑 `scenario preflight`；检查镜像仓库访问和架构                                                                                                                                  |
| worker 观测源不 ready | 观测盘是否精确挂载在 `${SYSFIELD_DATA_DIR}/campaigns`；卷标是否与 `SYSFIELD_OBS_VOLUME_ID` 一致；Tetragon 镜像和内核采集能力                                                                                |
| 蓝队看不到观测           | Match 的 observation 授权、assignment generation；控制面与 worker 的链路令牌是否逐字一致；worker 的 `SYSFIELD_OBSERVATION_INGEST_URL` 是否指向控制面 gateway；worker `observation-consumer` 日志。多宿主的管理端健康只反映本机 |
| B 榜扣分 403         | 服务凭据是否绑定正确的 `campaign_id`/`team_id`，`publisher` 是否与服务 subject 一致                                                                                                                |
| 赛后资源残留            | 先归档并等清理；查看 worker 的 topology 状态与清理回执，不要手工删状态库                                                                                                                                   |


### 9. 部署完成检查表

- [ ] 三台机器时间同步，管理网络和参赛者网络按预期隔离。
- [ ] 在控制面运行 `./sysfield doctor`，没有 `FAIL`，每个 `warn` 都有人确认过（含未设置 `capacity` 的 worker）。
- [ ] 每台 worker 上 `./sysfield worker preflight --env-file worker.env` 没有 `FAIL`，`./sysfield worker up --env-file worker.env` 已完成。
- [ ] SLA 探测（`blackbox`）覆盖每台 worker：每台 worker 的 join 文件都带 `sla`，`worker add` 的探测（含 `blackbox`）已通过。
- [ ] 控制面 `./sysfield config-check && ./sysfield up && ./sysfield health` 通过，管理端可登录。
- [ ] `./sysfield worker list --admin <管理员>` 里每台 worker 都是 `active`，名字等于各自 `SYSBOX_AGENT_ID`；`worker add` 的探测（含子网库存）已通过。
- [ ] 每台 worker 的观测盘精确挂载、卷标与 `SYSFIELD_OBS_VOLUME_ID` 一致，`observe` 服务运行。
- [ ] 每台 worker 对目标赛题 `scenario preflight` 通过。
- [ ] 赛题已导入，控制面能看到 revision；后加入的 worker 已由 `worker add` 回填并核对通过。
- [ ] 建赛、commit、open 完成，至少一个 Assignment 达到 ready。
- [ ] 队伍邀请、接入包、WireGuard 连通和 flag 提交通过。
- [ ] 蓝队能从环境所在 worker 的归档查询/导出；启用检测与评分时，两张服务凭据身份为 `detector` 与 `scorer`，B 榜 `publisher` 为 `scorer`，预览报告无错误后再发布。
- [ ] 归档/清理演练完成，worker 没有残留环境。

更细的宿主准备、升级和故障处理见[部署与配置](../guides/deploy.md)、[多宿主运行](../concepts/workers-and-placement.md)、[日常运维](../guides/run-a-competition.md)和[测试与验收](../../tests/README.md)。