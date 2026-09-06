# 访问数据面设计：独立特权进程

日期：2026-09-06
状态：待评审
前置：`agent-native-and-access.md`（访问是核心领域，数据面是 adapter）

本文定义 C3b：WireGuard 数据面的物理实现。关键决策是**形态 B——数据面是独立的特权进程**，与无特权的控制面分离。

## 一、为什么数据面必须独立

「访问」有两类根本不同的职责，混在一个进程里是错的：

| | 控制面 | 数据面 |
|---|---|---|
| 做什么 | 谁访问哪个环境、窗口、租约、凭证语义 | 隧道、路由、NAT、转发字节 |
| 需要特权 | 无 | TUN + NET_ADMIN + 宿主机网络 |
| 认识比赛 | 认识（team/assignment/campaign） | 不认识 |
| 部署 | 无特权容器 | 贴宿主机 |

网络基础设施的标准做法就是分开（kubelet vs CNI 插件）。「内置 wireguard-go」在 docker 容器里意味着控制面背上特权 + host 网络，代价比多一个进程更大。

因此 C3b 落地为：

```
cyberfieldd（控制面，无特权容器）           cyberfield-wg（数据面，特权，贴宿主机）
  app/access 编排                              wireguard-go device + 路由 + NAT
  adapter/wireguard 客户端  ──HTTP/JSON──▶    peer 注册 / 吊销 / 数据面信息
```

这**不违反**「访问是核心领域」——核心（编排、租约、凭证语义）在 `core/access` + `app/access`，数据面只是一个可换的 adapter 实现（此刻是 cyberfield-wg 进程，将来可换成内核 wireguard）。

## 二、职责边界

**cyberfield-wg 只做数据面，不认识比赛。** 它不知道 team、assignment、campaign、窗口——它只回答「给你注册一个 peer（公钥 + allowed IPs + tunnel IP）」「给你吊销一个 peer」「我的公钥和地址是什么」。

**cyberfieldd 做编排 + 序列化。** 参赛者 keypair 由 `core/access` 用 `crypto/ecdh` 生成（C3a 已做），数据面公钥/endpoint 由 cyberfield-wg 提供，cyberfieldd 把它们拼成完整 wg 配置。

## 三、cyberfield-wg 的 API（HTTP + JSON，本地）

```
GET  /v1/info                    → {"public_key": "...", "endpoint": "host:port"}
POST /v1/peers                   {"public_key": "...", "allowed_ips": [...], "tunnel_ip": "..."}
                                 → 202（注册到 wireguard 设备 + 配置路由）
DELETE /v1/peers/{public_key}    → 204（吊销，幂等）
GET  /health                     → 200
```

- `public_key` 是参赛者侧公钥（cyberfieldd 的 `core/access` 生成后传给它）。
- `allowed_ips` 是参赛者 tunnel IP 的地址（数据面用它对 peer 的流量做来源判断）。
- cyberfield-wg 自己的公钥和监听地址在 `/v1/info` 暴露，cyberfieldd 拿去序列化参赛者 config。

## 四、数据面内部：wireguard-go + 路由

cyberfield-wg 进程内跑一个 wireguard-go device：

1. `tun.CreateTUN("cfwg0", 1420)` 建 TUN；
2. `device.NewDevice(tun, bind, logger)` 建 device，`device.IpcSet` 设接口私钥；
3. 注册 peer = `IpcSet` 加 `public_key=…\nallowed_ip=…` 条目；
4. 路由/NAT：参赛者 tunnel 网段经 `cfwg0` 可达，转发到环境网段（`ip route` + `nftables`/`iptables` MASQUERADE）。

特权来源是 compose：cyberfield-wg 服务 `cap_add: NET_ADMIN`、挂 `/dev/net/tun`、`network_mode: host`（访问宿主机上 sysbox 建的环境网段）。

wireguard-go 模块用 `golang.zx2c4.com/wireguard`（原版，`device`/`tun`/`conn` 三个包）。

## 五、cyberfieldd 侧集成

`adapter/wireguard` 从「进程内库」改为「cyberfield-wg 的 HTTP 客户端」，实现 `app/access` 需要的端口：

```go
type Dataplane interface {
    Info(ctx) (PublicKey, Endpoint string, err error)
    RegisterPeer(ctx, publicKey string, allowedIPs []string, tunnelIP string) error
    DeregisterPeer(ctx, publicKey string) error
}
```

`app/access.GrantAccess` 增加两步：生成 keypair 后 `RegisterPeer`，拿到数据面 info 后把完整 wg 配置（Interface 私钥 + Peer 公钥/endpoint/allowed IPs）序列化进返回的凭证。

`RevokeAccess` 增加 `DeregisterPeer`。

## 六、实现分阶段

```
C3b-1  cmd/cyberfield-wg 进程：wireguard-go device + peer 注册/吊销 + /v1/info + /health
       数据面内部：TUN + device + 路由/NAT（可先用最小路由，NAT 细化后续）
C3b-2  adapter/wireguard 客户端 + app/access 集成（GrantAccess 调 RegisterPeer + 序列化完整 config）
       compose 加 cyberfield-wg 服务（NET_ADMIN + /dev/net/tun + host network）
```

## 七、验收

- [ ] cyberfield-wg 能起 device、注册/吊销 peer，`/v1/info` 返回公钥与地址
- [ ] cyberfieldd 的 GrantAccess 产出完整可用的 wg 配置（Interface + Peer 齐全）
- [ ] 参赛者拿 wg 配置能 ping 通环境节点（真隧道，C4 闭环的前置）
- [ ] cyberfield-wg 不含任何比赛词汇（架构测试）
