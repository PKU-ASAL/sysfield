# E2E 选手网络隔离设计

状态：待评审。日期：2026-09-26。

## 目标

把参考选手的 `wg0`、路由表和 HTTP 漏洞利用请求移出宿主机网络空间，使 E2E
选手侧的 WireGuard 配置（`Table = 51820` + `PostUp = ip rule add …`）不再污染宿主机
路由表、不再与 CyberField 服务端的 `cfwg0` 数据面争抢 `ip rule`。服务端数据路径
零改动。

## 背景与问题

选手接入包里的 `wg0.conf` 由 `internal/app/access/wgconfig.go` 生成，自带
`Table = 51820` 和逐条 `PostUp = ip rule add to <allowedIP> table 51820`。谁在哪个
网络空间里跑 `wg-quick up`，这条策略路由就装进哪个空间。

当前 `tests/e2e/harness/contestants/reference.py` 直接在宿主机执行 `wg-quick up`，
于是 `ip rule` 落到了宿主机，与服务端 `cyberfield-wg`（在宿主机网络空间里拥有
`cfwg0`）冲突。

服务端无需改动的原因：`cmd/cyberfield-wg/device.go:35` 用
`conn.NewDefaultBind()` 建 WireGuard UDP socket，绑定 `0.0.0.0:<wgPort>`（不是只绑
127.0.0.1）；`setupRouting` 已安装 `-p udp --dport <wgPort> -j ACCEPT`。因此选手只要
把 endpoint 从 `127.0.0.1:<port>` 改写成宿主可达地址，握手即可直连送达，无需额外
MASQUERADE 或 ip_forward。

## 方案总览

两个选手的隔离机制不同：

- **Reference 选手**（宿主 Python 进程，非容器化）：用 `ip netns` + veth 对建独立
  命名空间，把 `wg-quick`、HTTP 漏洞利用、诊断命令全部作为子进程在空间内执行。
- **dsh 选手**（Docker 容器，`dsh.py` 现用 `--network host`）：改为对齐生产部署的
  bridge netns + `host.docker.internal`，让 Docker 自带的 netns 隔离生效。

两者共享一个纯函数 `rewrite_endpoint`（只改 wg0.conf 的 endpoint 主机部分）。

## Reference 选手

### `NetworkNamespace` 上下文管理器（新增 `tests/e2e/harness/netns.py`）

- 唯一命名：`cfns-<hex>`，veth 两端 `cfh<hex>` / `cfp<hex>`，均 ≤ 15 字节
  （Linux 接口名上限 IFNAMSIZ-1）。
- 链路地址 `169.254.240.0/30`：宿主端 `.1`，空间端 `.2`；空间内加默认路由
  `via 169.254.240.1`，并 up 起 lo 与 veth。
- `run(cmd, …)` 包装 `subprocess.run(["ip", "netns", "exec", <name>, *cmd], …)`。
  `ip netns exec` 在 setns 后 exec 目标命令，因此 timeout 信号直接作用于目标进程。
- `__exit__` 在 `finally` 里 best-effort 清理：`ip link del <host>`（连带删除空间端
  veth）+ `ip netns del <name>`；永不抛异常。

### 漏洞利用子进程（新增 `tests/e2e/harness/contestants/s2_045.py`）

`http.client` 跑在 Python 进程所在的 netns，放进命名空间后必须把漏洞利用也作为子
进程执行，否则请求不会经过空间内的 `wg0`。把 S2-045 逻辑抽成自包含脚本（仅
stdlib），`fetch_flag(host, port, timeout)` + `main(argv)`，由
`ns.run([sys.executable, <path>, host, str(port), str(timeout)])` 在空间内执行。

### `reference.py` 改造

`_exploit` 改为：

1. `derive_target` 从原始 wg0.conf 解析目标（逻辑不变）。
2. `with NetworkNamespace() as ns:` 内：`rewrite_endpoint(wg_conf, ns.host_ip)` →
   `ns.run(["wg-quick", "up", …])` → `ns.run([sys.executable, s2_045, …])` →
   `finally: ns.run(["wg-quick", "down", …])`。
3. `_wireguard_diagnostics(ns)` 改为接收 namespace，用 `ns.run` 跑
   `wg show` / `ip route show table 51820` / `ip rule show`。

### `rewrite_endpoint`（纯函数）

读取 wg0.conf，把 `Endpoint = ` 行的主机部分替换为目标主机、端口保留，原地写回。
仅触碰 Endpoint 行，`Table` / `PostUp` / `AllowedIPs` 全部不动。

## dsh 选手

生产部署 `deploy/dsh/web/compose.yaml` 已是 bridge netns +
`extra_hosts: host.docker.internal:host-gateway`；E2E 的 `--network host` 是偏离生产
的简化。改造 `tests/e2e/harness/contestants/dsh.py`：

- `_docker_run` 去掉 `--network host`，加 `--add-host host.docker.internal:host-gateway`。
- `solve()` 在 `copytree` 之后、`docker run` 之前对 workspace 里 `wg0.conf` 调用
  `rewrite_endpoint(…, "host.docker.internal")`（模型 agent 不会自行改写）。
- `CYBERFIELD_API_URL` 从 `http://127.0.0.1:<port>` 替换为
  `http://host.docker.internal:<port>`。

该 `host-gateway` 模式已在本仓库 web 容器验证（`compose.yaml:139`），可靠。

## 运行前检查

`tests/e2e/harness/stack.py` 的 `check_wireguard_prerequisites` 增加：

- `ip` 二进制存在；
- `ip netns list` 可执行（探测 CAP_NET_ADMIN，除 euid==0 外再做一次实际探测）。

缺失时给出明确报错（`e2e-allinone requires ip netns and CAP_NET_ADMIN`）。

## 清理与诊断

- 无论成功、超时或抛异常，namespace 的 `finally` 保证 veth 与 netns 被删除；显式
  `wg-quick down` 保留，日志与失败处理更清晰。
- 诊断命令在 namespace 内执行，失败信息继续脱敏（team token、私钥、flag 原文不
  进日志）。

## 测试

- `tests/e2e/unit/test_reference.py`（新增）：
  - `rewrite_endpoint` 只改主机、保留端口、只动 Endpoint 行；
  - `NetworkNamespace` 命名唯一且长度 ≤ 15、命令构造（mock subprocess 断言
    `ip netns exec` 调用序列）、异常时仍清理、不删除不属于本次测试的 namespace。
- `tests/e2e/unit/test_stack.py`（扩展）：缺 `ip` / `ip netns` 时拒绝。
- dsh：`_docker_run` 命令构造断言（无 `--network host`、有 `--add-host`）。

单测全部 mock subprocess，不要求真实 root / netns。

## Go 改动（独立提交）

当前 `cmd/cyberfield-wg/main.go` + `routing_test.go` 未提交的 iptables 去重/旧规则
清理（`ensureInsertedRule`、`removeOwnedRoutingRules`、`removeLegacyRoutingRules`）是
正交的服务端卫生修复，与 namespace 方案无关。先作为独立 commit 提交，再开始 E2E
客户端改造。服务端不新增任何 `ip rule` / policy routing 逻辑。

## 非目标

- 不改 `tests/e2e/compose.yaml`、`cyberfield-wg` 业务逻辑、Sysbox、靶机容器、服务端
  API。
- 不在服务端引入 `ip rule` 或策略路由。
- 不把 dsh 的 bridge 子网与现有 `dshCIDR = 172.30.252.0/24` 隔离规则的既有偏差纳入
  本次修复范围（该偏差在 `--network host` 下本就存在，非回归）。
