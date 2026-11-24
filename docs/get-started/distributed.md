---
title: 分布式部署
description: 一台控制面加若干台 worker 的最短路径，以及三机部署的逐项说明与检查表。
---

# 分布式部署

这页只给**最短路径**，每一步一条命令；原理、环境文件逐项说明和排障见[三机部署]()与[多宿主运行](../concepts/workers-and-placement.md)。命令都来自 `./sysfield`，不需要手抄令牌。

> 状态：各条命令分别有单元测试，`detector` 一组和“空车队启动 + `worker add`”这一整条流程有真实多机验收（`make e2e-multihost-failover`、`make e2e-multihost-elastic`，后者尚未通过）。第一次按本页部署时，请把 `doctor` 的输出当作验收。

## 你需要的

| 机器 | 需要 |
| --- | --- |
| 每台 worker | Docker 与 Compose 插件、Python 3 与 PyYAML、Sysbox 镜像、后端镜像、观测源镜像（要观测时）、专用观测盘、时间同步；参赛者能访问它的 WireGuard 端口 |
| 控制面 | Docker 与 Compose、Python 3、后端与 web 镜像；能访问每台 worker 的管理地址 |
| 两者之间 | 一张管理网络；worker 的 Sysbox API 只发布在管理地址上，不对参赛者开放 |

## 1. 控制面先启动（没有 worker 也可以）

```sh
cp .env.example .env && chmod 600 .env     # 编辑：只填没有 # 的行；控制面设 PROFILES= 为空、SYSFIELD_WORKER_REGISTRY=database
make config-check && make up && make health
```

`SYSFIELD_WORKER_REGISTRY=database` 表示 worker 登记只在数据库里，控制面以“没有 worker”的状态启动：此时不会创建任何环境，队伍的环境等第一台 worker 加入后自动放置。用 `SYSFIELD_AUTH_ORIGIN` 打开管理端，用管理员登录一次，下面的命令要用这个管理员。

## 2. 每台 worker：安装、启动、加入

```sh
# 控制面上：生成 worker 包，复制到 worker 并解压到固定目录（worker 不需要仓库）
python3 scripts/worker_bundle.py --output /tmp/sysfield-worker.tgz

# 在 worker 上，解压目录里：生成秘密、worker.env 和 join 文件（只生成，不启动任何东西）
./sysfield worker init worker-01 \
  --advertise <本机管理地址> --endpoint <参赛者可达的本机地址> \
  --sysbox-image <SYSBOX_IMAGE> --image <SYSFIELD_IMAGE> \
  --tetragon-image <观测源镜像> --obs-volume-id <观测盘卷标识> \
  --control-url http://<控制面管理地址>:39882

# 启动这台 worker 自己的 Sysbox 与服务（一条命令）
./sysfield worker up --env-file worker.env

# 控制面上：把 join 文件交过来（不要贴进对话、工单或仓库），加入
scp <worker>:.../worker.join.json .        # 或：ssh <worker> cat worker.join.json | ./sysfield worker add --from - --admin <管理员>
./sysfield worker add --from worker.join.json --admin <管理员的邮箱或用户 ID>
./sysfield worker list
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

然后在管理端建赛、导入队伍、`commit`、`open`，见三机指南第 5 节。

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

旧实例（靠四个环境变量登记 worker、没有设 `SYSFIELD_WORKER_REGISTRY`）先用 `./sysfield worker import --admin <管理员>` 一次性迁移，见[三机部署]()的“旧实例：从环境变量迁移”。`import` 只是迁移工具，新部署用不到。

## 和以前相比省掉了什么

| | 以前 | 现在 |
| --- | --- | --- |
| worker 的 5 个秘密 | 手工生成 | `worker init` 生成 |
| 控制面的四个 JSON 变量 | 手抄令牌与地址，键要一致 | 不再需要：`worker add` 从 join 文件登记进数据库 |
| 写错的发现时机 | 控制面启动时才拒绝 | `worker add` 登记前就探测 |
| 检测与评分的凭据、密钥、环境文件 | 管理页手签、`tee` 写文件、手写 8 个变量 | `detector up` |
| 配置核对 | 读文档对表 | `doctor` |

## 仍然手动的

- B 榜发布方 `scorer` 需要管理员在管理端设置。
- 控制面 `.env` 里密钥类变量（主密钥、WireGuard 私钥、密码）仍要自己生成（`openssl rand -hex 32`）。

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
| worker-01/02 | 按赛题最坏装箱准备；每台至少能同时容纳可能落到它上面的全部环境 | Docker/Compose、Python 3 + PyYAML、WireGuard、独立数据目录；需要观测时另有专用观测盘 |


三台机器需要时间同步（NTP）。控制面与 worker 之间开放管理网络；worker 的 WireGuard 端口要对参赛者可达；worker 的 Sysbox API、接入控制口、子网库存和观测只读端口只开给控制面，不能暴露给参赛者。

#### 1.2 镜像

控制面只需要 `SYSFIELD_IMAGE` 和 `SYSFIELD_WEB_IMAGE`；每台 worker 还需要自己的 Sysbox 镜像和（启用观测时）固定版本的观测源镜像：

- `SYSFIELD_IMAGE`：控制面和 worker 共用的后端发布镜像；
- `SYSFIELD_WEB_IMAGE`：仅控制面使用的前端镜像；
- `SYSBOX_IMAGE`：worker 上 Sysbox API、host-supervisor、agent 共用的镜像；
- `SYSFIELD_TETRAGON_IMAGE`：worker 启用 `observe` 时使用的固定版本观测源镜像；
- 赛题声明的 OCI 镜像、kernel/rootfs 等制品（需要时预载到 worker）。

控制面构建或取得 `SYSFIELD_IMAGE` 后，把它推到 worker 能访问的 registry，或 `docker save`/`docker load` 到两台 worker。worker 不要从控制面的 Compose 项目里“借用”镜像。

### 2. 先启动两台 worker

控制面的 API 启动时会逐个核对 worker 清单；worker 没起来时控制面会拒绝启动，所以顺序是 **worker → 控制面**。

#### 2.1 生成并分发 worker 包

在控制面的仓库根执行：

```sh
python3 scripts/worker_bundle.py --output /tmp/sysfield-worker.tgz
```

把包复制到两台 worker 并解压到一个固定目录，例如 `/opt/sysfield-worker`。worker 不需要仓库 checkout。

#### 2.2 worker 环境文件

每台 worker 一份私有 `worker.env`，`chmod 600`，值不要复用。以 worker-01 为例：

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

# 启用观测时
PROFILES=access observe
SYSFIELD_TETRAGON_IMAGE=<固定版本观测源镜像>
SYSFIELD_OBS_VOLUME_ID=<worker-01 观测盘卷标识>
SYSFIELD_OBSERVATION_LINK_TOKEN=<本 worker 专用，至少 32 字符>
SYSFIELD_OBSERVATION_LINK_HOST_ADDR=<worker-01 管理地址>
SYSFIELD_OBSERVATION_INGEST_URL=http://<控制面管理地址>:39882/internal/observation-ingest
```

worker-02 复制同一份结构，改 `COMPOSE_PROJECT_NAME`、`SYSBOX_AGENT_ID`、两个 API token、数据库密码、WireGuard 私钥、地址、观测盘卷标识。`SYSBOX_AGENT_ID` 也必须与控制面清单里的 worker 名一致。不要在三台机器之间共享 Sysbox 签名密钥、数据库或 agent 注册。

`PROFILES=access observe` 才会在 worker 上启动 Tetragon、`observation-consumer` 和 `observation-reader`；不需要观测的 worker 设为 `PROFILES=access`。观测变量填好只是启用服务的必要条件，专用观测盘、卷标和控制面链路登记见 3.4。

#### 2.3 初始化每台 worker

在 worker 的解压目录执行：

```sh
./sysfield worker up --env-file worker.env
```

它按顺序做：只读检查（有冲突就在写任何东西前停下）、`prepare`、启动 `sysbox-postgres` 与 `sysbox-api`、`enroll`、再检查、启动其余服务。每步幂等，失败后修好再运行即可。等价的手动步骤（排障时可逐步执行）：

```sh
./sysfield sysbox check --env-file worker.env     # 只读，先看冲突
./sysfield sysbox prepare --env-file worker.env
python3 scripts/compose.py --env-file worker.env -- up -d sysbox-postgres sysbox-api
./sysfield sysbox enroll --env-file worker.env
python3 scripts/compose.py --env-file worker.env -- up -d
```

`prepare`/`enroll` 会写本机的 Sysbox 身份；已有完整身份时不要用重装来“修复”，先按[部署指南](single-host.md#新版-sysbox-首次初始化)核对。两台 worker 都完成后，分别在各自机器上确认 Sysbox API 健康，再进入控制面。

### 3. 控制平面

#### 3.1 实例配置

在控制面仓库根：

```sh
cp .env.example .env
chmod 600 .env
```

至少核对：

```dotenv
COMPOSE_PROJECT_NAME=sysfield-match
SYSFIELD_DATA_DIR=/var/lib/sysfield
# 纯控制面：不跑本机 Sysbox，也不跑本机观测源
PROFILES=
SYSFIELD_AUTH_MODE=local
SYSFIELD_AUTH_ORIGIN=https://match.example.edu
LOCAL_ADMIN_USERNAME=admin
LOCAL_ADMIN_PASSWORD=<至少 16 字节的强密码>
SYSFIELD_MASTER_KEY=<私有的 HMAC 主密钥>
SYSFIELD_GATEWAY_HOST_ADDR=<控制面管理地址>
SYSFIELD_GATEWAY_HOST_PORT=39882

# 新部署：registry 在数据库里，控制面先以“没有 worker”的状态启动，worker 之后用 `./sysfield worker add` 逐台加入
SYSFIELD_WORKER_REGISTRY=database
```

`PROFILES=` 表示纯控制面：不启动本机 Sysbox、`access`，也不启动本机 Tetragon 和 `observation-consumer`。`gateway`、`loki`、`grafana` 不受 profile 控制，仍会启动；worker 的观测由各 worker 的 `observe` 服务经 `gateway` 写入口进入在线视图。因此控制面不需要 `SYSFIELD_TETRAGON_IMAGE` 或观测盘，这些只在 worker 上。如果控制面自己也要承载环境，改成 `PROFILES=access observe`，并把本机 Sysbox 也写成第三个 worker；本指南不采用这种形态。`SYSFIELD_OBSERVATION_EXPECTED` 由实例解析器按 profile 推导，不要手工设置。

#### 3.2 启动与检查

```sh
make config-check
make up
make health
```

**不要在纯控制面上执行 `make bootstrap`**：它会初始化本机的 Sysbox 身份；三机形态的控制面没有本地 Sysbox。控制面只需要 `make config-check && make up && make health`。

`make health` 通过后，用 `SYSFIELD_AUTH_ORIGIN` 打开管理端并登录。首次登录应看到比赛、队伍、赛题和运行状态。此时还没有 worker，不会创建任何环境；队伍的环境会等到第一台 worker 加入后再放置。

控制面启动时不要求有 worker。worker 加入之后控制面不需要重启，见下一节。此前导入的赛题不会自动出现在新 worker 上，`worker add` 会把仍可能创建环境的赛题回填过去。

#### 3.3 worker 是如何加入控制面的

Sysbox 没有“主动注册到控制面”的流程。`./sysfield sysbox enroll` 只在 worker 本机完成 Sysbox 的 host/agent 身份注册，不会通知控制面；worker 也不会向控制面发现或拉取配置。加入是控制面侧的一次登记，登记信息保存在数据库里（令牌加密），所有 worker 都用同一条命令，第一台和第十台没有区别：

1. **在 worker 上**生成秘密、`worker.env` 和 join 文件（只生成，不启动任何东西）：

   ```sh
   ./sysfield worker init worker-01 --advertise <worker-01 管理地址> --endpoint <参赛者可达的 worker-01 地址> \
     --sysbox-image <SYSBOX_IMAGE> --image <SYSFIELD_IMAGE> \
     --tetragon-image <观测源镜像> --obs-volume-id <观测盘卷标识> --control-url http://<控制面管理地址>:39882
   ```

   名字必须等于该 worker 的 `SYSBOX_AGENT_ID`。命令写出 `worker.env` 和 `worker.join.json`（都是 0600，join 文件里有令牌，不会被打印）。重复运行会保留已有的秘密，只重写 join 文件。然后按 2.3 用 `./sysfield worker up` 启动这台 worker。
2. 把 `worker.join.json` 交给控制面主机，**不要贴进对话、工单或仓库**。可以用 `scp`，也可以不落盘直接用管道：
   `ssh <worker> cat worker.join.json | ./sysfield worker add --from - --admin <管理员>`。
3. **在控制面上**加入（`--admin` 是已批准的管理员，改动记在其名下；管理员要先登录过一次管理端）：

   ```sh
   ./sysfield worker add --from worker.join.json --admin <管理员>
   ```

   命令先从控制面主机探测这台 worker：它的 Sysbox 是否以这个名字应答、接入网关、观测读端和子网库存是否可达。**探测不通过就不登记**。通过后登记为 `pending`（不放环境、不被读取），把仍可能创建环境的赛题 revision 回填到这台 worker 并逐项核对摘要，全部到位才激活为 `active`。可重复运行：已经是 `pending` 的会接着做。
4. 命令**不会重启任何服务**：运行中的 `api` 与 `gateway` 每 5 秒比较一次登记的版本，看到变化就自己更新。**激活后几秒内**才会开始向这台 worker 放置；等待放置的环境会自动落到它上面，不用再动。
5. 验证：`./sysfield worker list`（不显示令牌）看到它是 `active`，`./sysfield doctor` 全绿。

其他命令：`worker cordon NAME` / `uncordon NAME` 停止或恢复向它放置新环境；`worker capacity NAME N` 设置环境数上限（0 表示只由 worker 自己准入）；`worker retire NAME --admin … --reason …` 永久退役（须先 cordon 并等环境释放，同名不能再用）。这些改动同样对运行中的服务即时生效。

##### 旧实例：从环境变量迁移

早先部署的实例用四个环境变量（`SYSFIELD_SYSBOX_WORKERS_JSON`、`SYSFIELD_GATEWAYS_JSON`、`SYSFIELD_SUBNET_INVENTORY_URLS`、`SYSFIELD_OBSERVATION_WORKERS_JSON`）登记 worker。这类实例不设 `SYSFIELD_WORKER_REGISTRY`，用 `./sysfield worker import --admin <管理员>` 一次性把它们搬进数据库，然后重建一次 `api` 与 `gateway`、删掉那四个变量，此后与新部署相同。`import` 只是迁移工具，新部署不需要它。

#### 3.4 启用观测服务

观测不是只填一个令牌就会工作。每台 worker 需要自己的专用观测盘和 `observe` profile；控制面需要登记每台 worker 的只读链路。按以下顺序做：

1. **每台 worker 准备观测盘。** 将独立文件系统直接挂载到 `${SYSFIELD_DATA_DIR}/campaigns`（本指南是 `/var/lib/sysfield-worker/campaigns`，生产服务一般是挂载在 `/data/sysfield-worker/campaigns`下），不能用系统盘目录、tmpfs、ramfs 或 overlay 代替。挂载后创建卷标：
   ```sh
    findmnt -no SOURCE,FSTYPE,TARGET /var/lib/sysfield-worker/campaigns
    printf %s '<worker-01-observation-volume>' | sudo tee /var/lib/sysfield-worker/campaigns/.sysfield-observation-volume
   ```

    卷标内容必须与 worker.env 的 `SYSFIELD_OBS_VOLUME_ID` 完全一致；空卷标或错误文件系统会让观测源拒绝启动。已有归档的路径先停写、备份、迁移并核对，不能直接覆盖。
2. **worker 打开 observe。** worker.env 设置 `PROFILES=access observe`、固定版本 `SYSFIELD_TETRAGON_IMAGE`、`SYSFIELD_OBS_VOLUME_ID`、本 worker 专用的 `SYSFIELD_OBSERVATION_LINK_TOKEN`（至少 32 字符）、`SYSFIELD_OBSERVATION_LINK_HOST_ADDR`，以及指向控制面 gateway 的 `SYSFIELD_OBSERVATION_INGEST_URL=http://<控制面管理地址>:39882/internal/observation-ingest`。然后重启 worker 栈：
   ```sh
    python3 scripts/compose.py --env-file worker.env -- up -d
   ```

    确认 `tetragon`、`observation-consumer`、`observation-reader` 都在运行；源健康、磁盘门禁与配额口径见[观测与证据](../concepts/observation.md)。
3. **控制面登记读端与写入口。** `SYSFIELD_GATEWAY_HOST_ADDR` 必须是 worker 可达的管理地址（本指南为控制面管理地址:39882）；`SYSFIELD_OBSERVATION_WORKERS_JSON` 为每台 worker 写 `{"url":"http://<worker 管理地址>:39883","token":"<该 worker 的 SYSFIELD_OBSERVATION_LINK_TOKEN>"}`。令牌与控制面条目必须逐字一致，且每台 worker 不能复用。更新：
   ```sh
    make deploy SERVICE="api gateway"
    make health
   ```
4. **端到端验证。** 新建并激活一个 Docker 节点的 Assignment，产生实际事件；确认事件写入该 worker 的 `${SYSFIELD_DATA_DIR}/campaigns/observations/<topology>/`，并能通过有观测授权的蓝队或管理员查询/导出读到同一批事件。纯控制面的观测健康只反映本机（`SYSFIELD_OBSERVATION_EXPECTED=false`），不能拿它判断 worker 的 Tetragon 是否 ready；worker 的源状态要看该 worker 的 Tetragon 健康与日志。
5. **范围。** worker 上的 Tetragon 采集的是 worker 宿主内核上的 Docker 节点；VM/Firecracker 节点需要在 guest 内采集，不能用宿主 Tetragon 代替。观测盘、卷标、配额和故障口径以[观测与证据](../concepts/observation.md)为准。

观测链路断开时，worker 的规范归档仍可能已经写入本地，但控制面的在线视图会缺数据；不要把它当成“没有事件”，先修链路或从该 worker 导出。

### 4. 赛题：镜像、预检、导入

#### 4.1 在每台 worker 预检

赛题最终可能落到任一 worker，所以每台 worker 都要能取得并检查它声明的制品。把赛题目录以只读方式放到 worker 上（例如 `/opt/sysfield-scenarios/<name>`），然后：

```sh
SYSFIELD_PREFLIGHT_HOST=local ./sysfield scenario preflight --dir /opt/sysfield-scenarios/<name>
```

预检会核对 HCL 的 SHA-256、镜像架构/固定摘要、kernel/rootfs 摘要；缺失镜像先按赛题的 `build/images.json` 或 `python3 scripts/scenario_images.py` 准备。tag-only 镜像可以通过，但会标为不可复现。

#### 4.2 导入到控制面

管理员界面可以直接导入赛题 bundle。自动化场景也可以用 CLI，但必须提供管理员会话：

```sh
export SYSFIELD_API_URL=http://127.0.0.1:39880
export SYSFIELD_COOKIE_FILE=/root/sysfield-admin.cookies   # 受保护，不提交仓库
./sysfield scenario import --all
# 或只导入一个目录
./sysfield scenario import --dir /path/to/<bundle>
```

导入会把 revision 发布到清单里的**每个** worker，并要求返回同一内容摘要；任一 worker 不可达则导入失败。重复导入相同内容返回同一个 revision。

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

在控制节点用一条命令完成（变量含义和手工等价做法见[检测 Docker 部署](../../deploy/detector/README.md)）：

1. **预览启动**：

   ```sh
   ./sysfield detector up <比赛 ID> --admin <已批准管理员的邮箱或用户 ID> --dry-run   # 先看它要做什么
   ./sysfield detector up <比赛 ID> --admin <管理员> --image sysfield-detector:<tag> \
     --platform-url http://<控制面地址>:<端口> --gateway-url http://<控制面地址>:<端口>
   ```

   命令用一次性容器签发 `detector` 与 `scorer` 两张凭据，令牌直接写进密钥文件；你不需要在管理页签发，也不会接触令牌。身份由命令固定，不会再出现把说明文字填进身份栏的问题。
2. **配置 B 榜发布方**（管理端，需要管理员会话）：比赛成绩页把 `publisher` 设为 `scorer`，`accept_until` 不早于比赛关闭。配置可再次修改，但不能删除。
3. **核对预览**：`./sysfield detector status <比赛 ID>` 显示评分报告摘要；报告中每个目标状态是 `preview`、没有错误，此时平台上没有任何扣分指令。
4. **发布**：确认无误后 `./sysfield detector publish <比赛 ID> --confirm <比赛 ID>`。命令只在报告新鲜、没有错误、有目标时才会切换。发布可纠正：用更高版本重发，可降为 0。

注意：主密钥 `SYSFIELD_MASTER_KEY` 也派生 gateway 的游标签名密钥，比赛期间不要轮换（见[部署与配置](../guides/deploy.md)）。

### 7. 日常运维与下线

```sh
make status
make health
```

- **worker 容量**：`capacity` 限制环境数；设 `cordoned: true` 停止新放置，已有环境清理完再从清单删除。不要直接删一个仍有环境的 worker。
- **归档/清理**：先归档比赛，等待清理完成；未释放资源仍占用 worker 名额。
- **备份**：控制面数据库、`SYSFIELD_DATA_DIR`、WireGuard/观测身份和 worker 状态卷分别备份；详见[运维](../guides/backup-restore.md#备份与恢复)。
- **升级**：先升级 worker 的 Sysbox 与 worker 栈，再升级控制面；升级前阅读[部署指南](../guides/upgrade.md#升级与回滚)和当前[变更记录](../project/changelog.md)。升级未演练前不要直接用于线上比赛。
- **观测**：Tetragon 是唯一写 canonical 归档的组件；worker 的观测盘和 ingest 地址不通时，先修链路，不要把缺失证据当成空归档。

### 8. 常见问题


| 现象                | 先查                                                                                                                                                                              |
| ----------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 控制面 API 启动即失败     | worker 清单里是否有不可达项；管理网络、`SYSBOX_API_TOKEN`、worker Sysbox 健康；worker 名是否等于该 worker 的 `SYSBOX_AGENT_ID`                                                                             |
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
- [ ] 两台 worker 的 Sysbox `check`/`prepare`/`enroll` 完成，API 健康。
- [ ] 控制面 `make config-check && make up && make health` 通过，管理端可登录。
- [ ] 三个按名字索引的 worker 清单（Sysbox、gateway、观测）键一致且等于各自 `SYSBOX_AGENT_ID`；子网库存地址齐全且可达。
- [ ] 每台 worker 的观测盘精确挂载、卷标与 `SYSFIELD_OBS_VOLUME_ID` 一致，`observe` 服务运行。
- [ ] 每台 worker 对目标赛题 `scenario preflight` 通过。
- [ ] 赛题已导入，控制面能看到 revision；新 worker 已重新导入。
- [ ] 建赛、commit、open 完成，至少一个 Assignment 达到 ready。
- [ ] 队伍邀请、接入包、WireGuard 连通和 flag 提交通过。
- [ ] 蓝队能从环境所在 worker 的归档查询/导出；启用检测与评分时，两张服务凭据身份为 `detector` 与 `scorer`，B 榜 `publisher` 为 `scorer`，预览报告无错误后再发布。
- [ ] 归档/清理演练完成，worker 没有残留环境。

更细的宿主准备、升级和故障处理见[部署与配置](../guides/deploy.md)、[多宿主运行](../concepts/workers-and-placement.md)、[日常运维](../guides/run-a-competition.md)和[测试与验收](../../tests/README.md)。