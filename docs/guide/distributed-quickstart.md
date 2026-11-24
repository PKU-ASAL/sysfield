# 分布式部署快速开始（1 台控制面 + N 台 worker）

这页只给**最短路径**，每一步一条命令；原理、环境文件逐项说明和排障见[三机部署](three-server-deployment.md)与[多宿主运行](../distributed-runtime.md)。命令都来自 `./sysfield`，不需要手抄令牌。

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

旧实例（靠四个环境变量登记 worker、没有设 `SYSFIELD_WORKER_REGISTRY`）先用 `./sysfield worker import --admin <管理员>` 一次性迁移，见[三机部署](three-server-deployment.md)的“旧实例：从环境变量迁移”。`import` 只是迁移工具，新部署用不到。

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
