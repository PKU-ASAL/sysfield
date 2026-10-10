> 历史设计：不代表当前运行契约。当前实现见 ../architecture.md 和 ../operations.md。

# CyberField 遥测数据入门：从启动平台到读到遥测

## 1. CyberField 是什么

一个靶场（CTF）编排平台，帮你部署隔离的赛题环境、给队伍发 WireGuard 接入，并**采集环境内的系统活动（遥测数据）**用于观测、防御和溯源。

遥测 = 环境靶机里进程的底层行为（进程启动/退出、文件访问、网络连接、系统调用），由内核探针 **Tetragon** 采集，流入 **Loki** 存储。

## 2. 架构与端口

```
环境靶机 → Tetragon(内核探针) → cyberfield-obs(采集) → Loki(存储)
                                   ↑
                     cyberfield-gateway(读取网关，鉴权 + 只读反代)
                                   ↑
                        你（带 token 调 API 读遥测）
```

| 服务 | 端口 | 作用 |
|---|---|---|
| cyberfieldd | 39880 | 主 API：比赛 / 队伍 / 接入包 |
| cyberfield-gateway | 39882 | 遥测读取网关（鉴权 + 只读反代） |
| cyberfield-web | 39888 | Web 前端（管理端 `/admin`、选手端 `/`） |

## 3. 前置条件

- Linux 主机 + Docker + Docker Compose
- 克隆 cyberfield 仓库，`cp .env.example .env` 并按需填写

## 4. 启动平台

```bash
# 在仓库根目录执行（项目名是 cyberfield，注意不是目录名 deploy）
docker compose --env-file .env -f deploy/compose.yaml up -d
curl -s http://127.0.0.1:39880/health   # 返回 200 即正常
```

## 5. 你需要两样东西

遥测按队伍隔离，读数据需要：

1. **contestant token** —— 形如 `cyberfield.<campaign>.<team>.<签名>`，标识「哪支队伍」
2. **assignment_id** —— 形如 `assign-xxxxxxxx`，标识「哪个靶场」

管理员登录后建赛 → 加队拿 token → 环境收敛（ready）后每个队伍得到 assignment_id。用平台脚本建赛会直接打印这两样。

## 6. 读取遥测

### 6.1 观测引用（元数据，开放接口）

不需要 token，直接读 cyberfieldd：

```bash
curl -s http://127.0.0.1:39880/v1/assignments/<assignment_id>/observations
```

返回观测事件的「引用」（来源、外部引用、时间、元数据），不是原始事件流。

### 6.2 实时遥测（原始事件流）★

走网关，需要 token：

```bash
TOKEN="cyberfield.<campaign>.<team>.<sig>"
ASSIGN="assign-xxxxxxxxxxxxxxxx"

curl -s "http://127.0.0.1:39882/v1/assignments/${ASSIGN}/observations/stream?start=<unix_nano>&end=<unix_nano>&limit=50" \
     -H "Authorization: Bearer ${TOKEN}"
```

参数：`start`/`end`（纳秒级 Unix 时间戳）、`limit`（条数）、`event_type`（可选，如 `process_exec` / `process_exit` / `process_kprobe`）。

网关会**按你的队伍自动注入 topology 过滤**，只能读到自己的环境。

### 6.3 用现成脚本（推荐）

```bash
python3 deploy/dsh-web/skills/cyberfield/scripts/observe-stream.py \
    <token> <assignment_id> \
    --gateway-url http://127.0.0.1:39882 \
    --lookback 60 --follow      # 持续尾随，逐行打印新事件，Ctrl-C 停止
```

（脚本默认 `--gateway-url http://host.docker.internal:39882`，在容器内用；宿主机上改成 `127.0.0.1`。）

## 7. 关键：先让环境「动起来」

遥测只在有进程活动时才有数据。环境静止时 `stream` 返回空是**正常的**，不是接口坏了。

测试时先在环境里跑点东西（`ls`、`cat`、`curl`、执行脚本、让扫描器扫一遍），再读遥测，就能看到 `process_exec` 之类的对应事件。

## 8. 常见问题

| 现象 | 原因 |
|---|---|
| `stream` 返回空 | 环境无进程活动，先跑点命令 |
| `401` | token 无效 / 过期 / 不完整 |
| `403` | token 对，但 assignment 不属于你这队 |
| `404` | assignment_id 不存在 |
| 比赛窗口已关 | 遥测读取**不受窗口影响**，仍可读（接入包才受窗口限制） |

## 9. 小结

```
启动平台 → 建赛加队拿 token + assignment_id
        → 让环境跑起来（产生活动）
        → curl 或脚本调 /observations/stream
        → 看到原始遥测事件
```

走通这条链路，就完成了「平台搭建 → 遥测读取」的闭环，可以接着做防御检测和溯源分析了。
