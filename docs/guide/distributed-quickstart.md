# 分布式部署快速开始（1 台控制面 + N 台 worker）

这页只给**最短路径**，每一步一条命令；原理、环境文件逐项说明和排障见[三机部署](three-server-deployment.md)与[多宿主运行](../distributed-runtime.md)。命令都来自 `./sysfield`，不需要手抄令牌。

> 状态：各条命令分别有单元测试，`detector` 一组有真实栈验收；**`worker init` 到 `worker add` 这一整条流程还没有在真实多机上完整走过一遍**（E2E 里按命令登记的开关已写好但没有运行）。第一次按本页部署时，请把 `doctor` 的输出当作验收。

## 你需要的

| 机器 | 需要 |
| --- | --- |
| 每台 worker | Docker 与 Compose 插件、Python 3 与 PyYAML、Sysbox 镜像、后端镜像、观测源镜像（要观测时）、专用观测盘、时间同步；参赛者能访问它的 WireGuard 端口 |
| 控制面 | Docker 与 Compose、Python 3、后端与 web 镜像；能访问每台 worker 的管理地址 |
| 两者之间 | 一张管理网络；worker 的 Sysbox API 只发布在管理地址上，不对参赛者开放 |

## 1. 在每台 worker 上（顺序：先 worker，后控制面）

控制面启动时会核对每台已登记的 worker，任何一台不应答它就拒绝启动，所以 worker 先起。

```sh
# 控制面上：生成 worker 包，复制到 worker 并解压到固定目录（worker 不需要仓库）
python3 scripts/worker_bundle.py --output /tmp/sysfield-worker.tgz

# 在 worker 上，解压目录里：生成秘密、worker.env 和 join 文件（只生成，不启动任何东西）
./sysfield worker init worker-01 \
  --advertise <本机管理地址> --endpoint <参赛者可达的本机地址> \
  --sysbox-image <SYSBOX_IMAGE> --image <SYSFIELD_IMAGE> \
  --tetragon-image <观测源镜像> --obs-volume-id <观测盘卷标识> \
  --control-url http://<控制面管理地址>:39882

# 启动这台 worker 自己的 Sysbox 与服务（这几步仍是手动的）
./sysfield sysbox check --env-file worker.env
./sysfield sysbox prepare --env-file worker.env
python3 scripts/compose.py --env-file worker.env -- up -d sysbox-postgres sysbox-api
./sysfield sysbox enroll --env-file worker.env
python3 scripts/compose.py --env-file worker.env -- up -d
```

`worker-01` 必须等于它的 `SYSBOX_AGENT_ID`。`init` 写出 `worker.env` 和 `worker.join.json`（都是 0600，join 文件里有令牌，不会被打印），重复运行会保留已有秘密。每多一台 worker 就重复这一节，名字不同。

## 2. 在控制面上

```sh
cp .env.example .env && chmod 600 .env     # 编辑：只填没有 # 的行；控制面设 PROFILES= 为空
scp <worker>:.../worker.join.json .        # 每台 worker 一份；不要贴进对话、工单或仓库

./sysfield worker add --from worker.join.json    # 每台一次：先探测再登记
./sysfield worker list

make config-check && make up && make health
./sysfield doctor
```

`worker add` 会先探测：这台 worker 的 Sysbox 是否以该名字应答、接入网关、观测读端、子网库存是否可达，**不通过就不登记**。通过后写入 `<数据根>/workers.json` 和 `.env` 里由命令管理的区块（不要手改）。它不重启服务；第一次部署时随后的 `make up` 就会读到。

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

1. 在新 worker 上做第 1 节。
2. 把 join 文件复制到控制面，`./sysfield worker add --from worker.join.json`。
3. **在没有环境正在创建、没有人提交时**重建 `api` 与 `gateway`：执行 `make deploy SERVICE="api gateway"`，然后 `make health`（生产上要先用 `docker compose --dry-run up -d --no-deps api gateway` 确认只会重建这两个，见[运维指南](../operations.md)）。
4. 重新 `./sysfield scenario import --all`，让新 worker 拿到已发布的赛题。
5. `./sysfield doctor`。

目前加 worker 仍要重建这两个服务；把登记导入数据库（`worker import`，见[多宿主运行](../distributed-runtime.md#登记保存在数据库里可选迁移-042)）后，cordon、uncordon、capacity 已经可以对运行中的服务生效，新增 worker 随后一步实现。

## 和以前相比省掉了什么

| | 以前 | 现在 |
| --- | --- | --- |
| worker 的 5 个秘密 | 手工生成 | `worker init` 生成 |
| 控制面的四个 JSON 变量 | 手抄令牌与地址，键要一致 | `worker add` 从 join 文件渲染，键天然一致 |
| 写错的发现时机 | 控制面启动时才拒绝 | `worker add` 登记前就探测 |
| 检测与评分的凭据、密钥、环境文件 | 管理页手签、`tee` 写文件、手写 8 个变量 | `detector up` |
| 配置核对 | 读文档对表 | `doctor` |

## 仍然手动的

- worker 上的 `sysbox prepare/enroll` 和启动（`init` 只生成文件）。
- 新增 worker 后重建 `api`、`gateway` 并重新导入赛题。
- B 榜发布方 `scorer` 需要管理员在管理端设置。
- 控制面 `.env` 里密钥类变量（主密钥、WireGuard 私钥、密码）仍要自己生成（`openssl rand -hex 32`）。
