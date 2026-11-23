# 三机部署：1 台控制平面 + 2 台 Sysbox worker

本文是把 sysfield-match 部署到三台 Linux 服务器的操作顺序。目标形态是：

```
控制平面（一台）                          worker-01 / worker-02（各一台）
sysfield-match、PostgreSQL、web、gateway 每台一套完整 Sysbox：状态库、API、
不运行 Sysbox，不承载赛题环境             host-supervisor、agent、access、观测链路
```

每个环境只落在一台 worker 上，控制面在第一次 Apply 前记录放置，之后不再迁移。worker 之间不需要互通；控制面通过管理网络访问 worker。详细职责与不变量见[架构](../architecture.md)、[边界](../boundaries.md)和[多宿主运行](../distributed-runtime.md)。

## 1. 准备

### 1.1 三台机器


| 角色           | 建议配置                            | 必须有的东西                                                         |
| ------------ | ------------------------------- | -------------------------------------------------------------- |
| 控制平面         | 4–8 vCPU、8–16 GiB、100 GiB+      | Docker/Compose、Python 3 + PyYAML、仓库 checkout、独立数据目录            |
| worker-01/02 | 按赛题最坏装箱准备；每台至少能同时容纳可能落到它上面的全部环境 | Docker/Compose、Python 3 + PyYAML、WireGuard、独立数据目录；需要观测时另有专用观测盘 |


三台机器需要时间同步（NTP）。控制面与 worker 之间开放管理网络；worker 的 WireGuard 端口要对参赛者可达；worker 的 Sysbox API、接入控制口、子网库存和观测只读端口只开给控制面，不能暴露给参赛者。

### 1.2 镜像

控制面只需要 `SYSFIELD_IMAGE` 和 `SYSFIELD_WEB_IMAGE`；每台 worker 还需要自己的 Sysbox 镜像和（启用观测时）固定版本的观测源镜像：

- `SYSFIELD_IMAGE`：控制面和 worker 共用的后端发布镜像；
- `SYSFIELD_WEB_IMAGE`：仅控制面使用的前端镜像；
- `SYSBOX_IMAGE`：worker 上 Sysbox API、host-supervisor、agent 共用的镜像；
- `SYSFIELD_TETRAGON_IMAGE`：worker 启用 `observe` 时使用的固定版本观测源镜像；
- 赛题声明的 OCI 镜像、kernel/rootfs 等制品（需要时预载到 worker）。

控制面构建或取得 `SYSFIELD_IMAGE` 后，把它推到 worker 能访问的 registry，或 `docker save`/`docker load` 到两台 worker。worker 不要从控制面的 Compose 项目里“借用”镜像。

## 2. 先启动两台 worker

控制面的 API 启动时会逐个核对 worker 清单；worker 没起来时控制面会拒绝启动，所以顺序是 **worker → 控制面**。

### 2.1 生成并分发 worker 包

在控制面的仓库根执行：

```sh
python3 scripts/worker_bundle.py --output /tmp/sysfield-worker.tgz
```

把包复制到两台 worker 并解压到一个固定目录，例如 `/opt/sysfield-worker`。worker 不需要仓库 checkout。

### 2.2 worker 环境文件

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

### 2.3 初始化每台 worker

在 worker 的解压目录执行：

```sh
./sysfield sysbox check --env-file worker.env     # 只读，先看冲突
./sysfield sysbox prepare --env-file worker.env
python3 scripts/compose.py --env-file worker.env -- up -d sysbox-postgres sysbox-api
./sysfield sysbox enroll --env-file worker.env
python3 scripts/compose.py --env-file worker.env -- up -d
```

`prepare`/`enroll` 会写本机的 Sysbox 身份；已有完整身份时不要用重装来“修复”，先按[部署指南](../deployment.md#新版-sysbox-首次初始化)核对。两台 worker 都完成后，分别在各自机器上确认 Sysbox API 健康，再进入控制面。

## 3. 控制平面

### 3.1 实例配置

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

SYSFIELD_SYSBOX_WORKERS_JSON={"worker-01":{"url":"http://<worker-01 管理地址>:39876","token":"<worker-01 SYSBOX_API_TOKEN>"},"worker-02":{"url":"http://<worker-02 管理地址>:39876","token":"<worker-02 SYSBOX_API_TOKEN>"}}
SYSFIELD_GATEWAYS_JSON={"worker-01":{"id":"gateway-worker-01","url":"http://<worker-01 管理地址>:39881","control_token":"<worker-01 SYSFIELD_WG_CONTROL_TOKEN>"},"worker-02":{"id":"gateway-worker-02","url":"http://<worker-02 管理地址>:39881","control_token":"<worker-02 SYSFIELD_WG_CONTROL_TOKEN>"}}
SYSFIELD_SUBNET_INVENTORY_URLS=["http://<worker-01 管理地址>:39892/network-subnets","http://<worker-02 管理地址>:39892/network-subnets"]
SYSFIELD_OBSERVATION_WORKERS_JSON={"worker-01":{"url":"http://<worker-01 管理地址>:39883","token":"<worker-01 OBSERVATION_LINK_TOKEN>"},"worker-02":{"url":"http://<worker-02 管理地址>:39883","token":"<worker-02 OBSERVATION_LINK_TOKEN>"}}
```

`PROFILES=` 表示纯控制面：不启动本机 Sysbox、`access`，也不启动本机 Tetragon 和 `observation-consumer`。`gateway`、`loki`、`grafana` 不受 profile 控制，仍会启动；worker 的观测由各 worker 的 `observe` 服务经 `gateway` 写入口进入在线视图。因此控制面不需要 `SYSFIELD_TETRAGON_IMAGE` 或观测盘，这些只在 worker 上。如果控制面自己也要承载环境，改成 `PROFILES=access observe`，并把本机 Sysbox 也写成第三个 worker；本指南不采用这种形态。`SYSFIELD_OBSERVATION_EXPECTED` 由实例解析器按 profile 推导，不要手工设置。

### 3.2 启动与检查

```sh
make config-check
make up
make health
```

**不要在纯控制面上执行 `make bootstrap`**：它会初始化本机的 Sysbox 身份；三机形态的控制面没有本地 Sysbox。控制面只需要 `make config-check && make up && make health`。

`make health` 通过后，用 `SYSFIELD_AUTH_ORIGIN` 打开管理端并登录。首次登录应看到比赛、队伍、赛题和运行状态；如果 API 因 worker 不可达拒绝启动，先回到第 2 步修 worker，控制面配置不用改。

登记或追加 worker 后，更新 `api`/`gateway`：

```sh
make deploy SERVICE="api gateway"
make health
```

控制面启动时会核对每个 worker 的 Sysbox 能力；任一不可达或不满足契约即拒绝启动。worker 加进来后，此前导入的赛题不会自动出现在新 worker 上，需要重新导入同一份 bundle（内容相同则 revision 不变）。

### 3.3 worker 是如何加入控制面的

Sysbox 没有“主动注册到控制面”的流程。`./sysfield sysbox enroll` 只在 worker 本机完成 Sysbox 的 host/agent 身份注册，不会通知控制面；worker 也不会向控制面发现或拉取配置。加入是控制面侧的一次静态登记：

#### 用命令登记（推荐）

登记信息只有一个来源，不需要在四个变量里重复抄同一个 worker：

1. **在 worker 上**生成秘密、`worker.env` 和 join 文件（只生成，不启动任何东西）：

   ```sh
   ./sysfield worker init worker-01 --advertise <worker-01 管理地址> --endpoint <参赛者可达的 worker-01 地址> \
     --sysbox-image <SYSBOX_IMAGE> --image <SYSFIELD_IMAGE> \
     --tetragon-image <观测源镜像> --obs-volume-id <观测盘卷标识> --control-url http://<控制面管理地址>:39882
   ```

   名字必须等于该 worker 的 `SYSBOX_AGENT_ID`。命令写出 `worker.env` 和 `worker.join.json`（都是 0600，join 文件里有令牌，不会被打印）。重复运行会保留已有的秘密，只重写 join 文件。之后按 2.3 启动这台 worker。
2. 把 `worker.join.json` 用 `scp` 复制到控制面主机，**不要贴进对话、工单或仓库**。
3. **在控制面上**登记：

   ```sh
   ./sysfield worker add --from worker.join.json
   ```

   命令先从控制面主机探测这台 worker：它的 Sysbox 是否以这个名字应答、接入网关、观测读端和子网库存是否可达。**探测不通过就不登记**，因为任何一台不可达都会让控制面拒绝启动。通过后把条目写进 `<数据根>/workers.json`（0600），并更新 `.env` 里由命令管理的区块（标记行之间，不要手改）。
4. 命令**不会重启任何服务**。选在没有环境正在创建、没有人提交的时刻，再更新并检查：

   ```sh
   make deploy SERVICE="api gateway"
   make health
   ```

5. 重新导入赛题，让新 worker 拿到已发布的 revision（`./sysfield scenario import`）。

其他命令：`./sysfield worker list` 查看登记情况（不显示令牌）；`worker cordon NAME` / `uncordon NAME` 停止或恢复向它放置新环境；`worker capacity NAME N` 设置环境数上限（0 表示只由 worker 自己准入）；改动同样要在重建 `api` 和 `gateway` 后生效。**已经手写了这四个变量的实例**先运行 `./sysfield worker adopt --dry-run`，确认无误再去掉 `--dry-run`：它把手写的变量收进 `workers.json`，并校验渲染结果与原变量逐项一致，不一致就拒绝；原文件保存为 `.env.pre-adopt`。

#### 手写变量（等价做法）

1. 从每台 worker 的私有 `worker.env` 取得它的 Sysbox API 地址与 `SYSBOX_API_TOKEN`、接入网关控制地址与 `SYSFIELD_WG_CONTROL_TOKEN`、子网库存地址，以及观测只读地址与 `SYSFIELD_OBSERVATION_LINK_TOKEN`。
2. 在控制面 `.env` 写入 `SYSFIELD_SYSBOX_WORKERS_JSON`、`SYSFIELD_GATEWAYS_JSON`、`SYSFIELD_SUBNET_INVENTORY_URLS` 和 `SYSFIELD_OBSERVATION_WORKERS_JSON`。三个按名字索引的清单使用同一个 worker 名作键；这个名字必须等于该 worker 的 `SYSBOX_AGENT_ID`，因为 Sysbox 的 placement 响应以 agent ID 返回它，控制面按名字路由。子网库存是地址数组，不按名字索引。
3. 更新并检查：
   ```sh
    make deploy SERVICE="api gateway"
    make health
   ```

    API 启动时逐个调用每个 worker 的 `/v1/capabilities`；任一台不可达或能力不满足，控制面拒绝启动，不会猜测或跳过。
4. 追加 worker 时重复以上步骤，并重新导入赛题；新 worker 没有此前的 revision。

`SYSFIELD_SYSBOX_WORKERS_JSON` 的条目是 `{name: {url, token, capacity?, cordoned?}}`；url 必须是纯 http(s) 源地址，不能带路径、查询或用户信息，token 不能含空白。`SYSFIELD_OBSERVATION_WORKERS_JSON` 的每台 worker 需要独立的 url 和至少 32 字符的链路令牌，不能复用。控制面不保存 worker 的 Sysbox 数据库、签名密钥或接入私钥；从清单删除一个仍有环境的 worker 不会清理那台机器上的资源，应先设 `cordoned` 并排空。

### 3.4 启用观测服务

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

    确认 `tetragon`、`observation-consumer`、`observation-reader` 都在运行；源健康、磁盘门禁与配额口径见[观测与证据](../observation.md)。
3. **控制面登记读端与写入口。** `SYSFIELD_GATEWAY_HOST_ADDR` 必须是 worker 可达的管理地址（本指南为控制面管理地址:39882）；`SYSFIELD_OBSERVATION_WORKERS_JSON` 为每台 worker 写 `{"url":"http://<worker 管理地址>:39883","token":"<该 worker 的 SYSFIELD_OBSERVATION_LINK_TOKEN>"}`。令牌与控制面条目必须逐字一致，且每台 worker 不能复用。更新：
   ```sh
    make deploy SERVICE="api gateway"
    make health
   ```
4. **端到端验证。** 新建并激活一个 Docker 节点的 Assignment，产生实际事件；确认事件写入该 worker 的 `${SYSFIELD_DATA_DIR}/campaigns/observations/<topology>/`，并能通过有观测授权的蓝队或管理员查询/导出读到同一批事件。纯控制面的观测健康只反映本机（`SYSFIELD_OBSERVATION_EXPECTED=false`），不能拿它判断 worker 的 Tetragon 是否 ready；worker 的源状态要看该 worker 的 Tetragon 健康与日志。
5. **范围。** worker 上的 Tetragon 采集的是 worker 宿主内核上的 Docker 节点；VM/Firecracker 节点需要在 guest 内采集，不能用宿主 Tetragon 代替。观测盘、卷标、配额和故障口径以[观测与证据](../observation.md)为准。

观测链路断开时，worker 的规范归档仍可能已经写入本地，但控制面的在线视图会缺数据；不要把它当成“没有事件”，先修链路或从该 worker 导出。

## 4. 赛题：镜像、预检、导入

### 4.1 在每台 worker 预检

赛题最终可能落到任一 worker，所以每台 worker 都要能取得并检查它声明的制品。把赛题目录以只读方式放到 worker 上（例如 `/opt/sysfield-scenarios/<name>`），然后：

```sh
SYSFIELD_PREFLIGHT_HOST=local ./sysfield scenario preflight --dir /opt/sysfield-scenarios/<name>
```

预检会核对 HCL 的 SHA-256、镜像架构/固定摘要、kernel/rootfs 摘要；缺失镜像先按赛题的 `build/images.json` 或 `python3 scripts/scenario_images.py` 准备。tag-only 镜像可以通过，但会标为不可复现。

### 4.2 导入到控制面

管理员界面可以直接导入赛题 bundle。自动化场景也可以用 CLI，但必须提供管理员会话：

```sh
export SYSFIELD_API_URL=http://127.0.0.1:39880
export SYSFIELD_COOKIE_FILE=/root/sysfield-admin.cookies   # 受保护，不提交仓库
./sysfield scenario import --all
# 或只导入一个目录
./sysfield scenario import --dir /path/to/<bundle>
```

导入会把 revision 发布到清单里的**每个** worker，并要求返回同一内容摘要；任一 worker 不可达则导入失败。重复导入相同内容返回同一个 revision。

## 5. 建赛与开赛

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

## 6. 参赛者、蓝队与 B 榜

- 队伍用一次性邀请激活，换取长期 token；下载接入包时控制面按放置记录选择对应 worker 的接入网关。
- 蓝队按 Match 的 observation 授权读取/导出；观测前端和导出都必须绑定当前 assignment generation。
- B 榜启用与发布方配置在管理端完成，检测与评分的部署见下一节。

### 6.1 检测与评分（每场比赛一套，部署在控制节点）

检测服务（detection）和评分服务（scorer）绑定一场比赛，独立于主 compose 项目运行，各自只拿自己的密钥。完整变量、密钥文件和固定值见[检测 Docker 部署](../../deploy/detector/README.md)，行为与限制见[检测指南](../detection.md)。

> 当前是手工流程；引入 `./sysfield detector up` 后，这一节会改为一条命令，本节的签发和写文件步骤随之取消。

1. **签发两张比赛级服务凭据**（管理端 → 服务凭据，选这场比赛）。服务身份一栏**只填** `detector` 和 `scorer`，不要附带中文说明，否则身份会变成别的字符串，B 榜发布会被平台以 403 拒绝：

   | 名称（建议） | 服务身份 | 授权用途 |
   | --- | --- | --- |
   | `detector-<比赛简称>` | `detector` | 检测服务：读取观测（`analysis:observations:read`） |
   | `scorer-<比赛简称>` | `scorer` | 评分服务：读取本场 B 榜数据并发布扣减（`scoring:read` 加 `scoring:adjustment:write`） |

   有效期要晚于 B 榜 `accept_until`。令牌只显示一次，**不要贴进对话或文档**。
2. **写密钥文件**：在控制节点的 `DETECTOR_SECRET_DIR`（建议 `/etc/sysfield/detector`，目录 0750，文件 0640，属主 root、组 10001）放四个文件：`detector-platform-token`、`scorer-platform-token`（上一步的两个令牌，用 `read -rs` 读入再写文件，不经过命令行参数），以及自己生成的 `detector-api-token`、`detector-cursor-key`（各 `openssl rand -hex 32`）。
3. **配置 B 榜发布方**：比赛成绩页把 `publisher` 设为 `scorer`，`accept_until` 不早于比赛关闭。配置可再次修改，但不能删除。
4. **以预览启动**：填 `deploy/detector/.env.example` 对应的私有配置（`BSCORE_MODE=preview`），先 `--dry-run`，再启动 `detector`，确认 `/v1/sources` 无错误后启动 `scorer`（`--profile scoring`）。
5. **核对预览**：`report.json` 中每个目标状态为 `preview`，没有错误，预计比例符合预期；此时平台上没有任何扣分指令。
6. **发布**：确认后把 `BSCORE_MODE` 改为 `publish` 并重建 `scorer`。发布可纠正：用更高版本重发，可降为 0。

注意：主密钥 `SYSFIELD_MASTER_KEY` 也派生 gateway 的游标签名密钥，比赛期间不要轮换（见[部署与配置](../deployment.md)）。

## 7. 日常运维与下线

```sh
make status
make health
```

- **worker 容量**：`capacity` 限制环境数；设 `cordoned: true` 停止新放置，已有环境清理完再从清单删除。不要直接删一个仍有环境的 worker。
- **归档/清理**：先归档比赛，等待清理完成；未释放资源仍占用 worker 名额。
- **备份**：控制面数据库、`SYSFIELD_DATA_DIR`、WireGuard/观测身份和 worker 状态卷分别备份；详见[运维](../operations.md#备份与恢复)。
- **升级**：先升级 worker 的 Sysbox 与 worker 栈，再升级控制面；升级前阅读[部署指南](../deployment.md#升级与回滚)和当前[变更记录](../CHANGELOG.md)。升级未演练前不要直接用于线上比赛。
- **观测**：Tetragon 是唯一写 canonical 归档的组件；worker 的观测盘和 ingest 地址不通时，先修链路，不要把缺失证据当成空归档。

## 8. 常见问题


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


## 9. 部署完成检查表

- [ ] 三台机器时间同步，管理网络和参赛者网络按预期隔离。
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

更细的宿主准备、升级和故障处理见[部署与配置](../deployment.md)、[多宿主运行](../distributed-runtime.md)、[日常运维](../operations.md)和[测试与验收](../testing.md)。