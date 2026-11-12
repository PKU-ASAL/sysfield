# Panabit 网络接入

Panabit 使用 KVM/libvirt 虚机，配置两块虚拟网卡：

```text
管理网卡  → 管理网络，只用于设备管理和导出
采集网卡  → 专用镜像网络，只接收 WireGuard 解密后比赛流量的副本
```

采集网卡不配置比赛网关地址、不承担 NAT、不参与 Sysbox Host 路由，也不允许成为
默认路由。Panabit 停止或重启时，选手到题目环境的正常转发必须继续工作。

## 流量边界

```text
选手
  ⇅ WireGuard
控制平面 cfwg0
  ├── 正常路径：Assignment CIDR 路由到 Sysbox Host
  └── 镜像路径：panabit-mirror → Panabit 采集网卡
```

`cfwg0` 是三层 TUN 接口，不能直接假设可以加入二层 bridge。实际镜像应由控制平面
在解密后的转发边界提供，使用经过核验的 veth/bridge/OVS 或三层复制方式。实施前必须
确认 Panabit 的采集网卡格式要求以及 KVM 虚拟交换机的镜像能力。

镜像必须同时包含选手到环境和环境返回选手的方向，并尽量在 SNAT 之前复制，以保留
WireGuard 隧道源地址和 Assignment 目标地址。镜像副本不应包含数据库、Sysbox API、
宿主机管理或 WireGuard 外层 UDP 流量。

## 验收顺序

1. 用两个测试 peer 验证管理网卡和采集网卡的隔离。
2. 验证 Panabit 能看到双向内层流量、源/目的 IP 和 IP 对统计。
3. 验证关闭 Panabit 后比赛转发不受影响。
4. 验证 NAT、重连、地址复用和多宿主路由不会把一个队伍归到另一个队伍。
5. 再按 36 个 peer 的峰值带宽、包速率、并发连接和磁盘增长做压测。
