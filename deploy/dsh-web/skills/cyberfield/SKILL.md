---
name: cyberfield
description: 接入并攻击 CyberField 靶场——拨 wireguard 隧道进环境网段、按题面打漏洞拿 flag 提交；蓝队则读观测溯源加固。当你要对 CyberField 环境发起攻击或防御时调用。
---

# CyberField 靶场接入与攻防

你通过 WireGuard 接入 CyberField 环境网段，按题面攻击拿 flag（红队），或读观测
溯源加固（蓝队）。本 skill 是 dsh-web 的**可插拔平台接入**：dsh-web 容器平台无关，
接入 CyberField 的能力全部由本 skill 提供。

## 三要素模型

你跟平台的每次交互只需要三个正交的量，脚本都不内嵌任何 team 信息：

- **token**：你的 contestant token，每个 team 一个，由**用户提供**。
- **assignment_id**：你要打的那个靶场（环境实例）的 id，由**用户提供**。
- **flag**：你拿到的 flag 值。

所以**先向用户索取 token 和 assignment_id**（token 由管理员在平台 mint，用户转交给你）。

## 1. 接入

```bash
python3 "$DSH_HOME/skills/cyberfield/scripts/access.py" <token> <assignment_id>
```

调平台拿 WireGuard 配置 → `wg-quick up` 拨号进环境网段 → 打印题面。

## 2. 攻击（红队）

- 先扫描接入的子网，发现存活节点和开放端口（nmap / curl / python 等本机工具）。
- 按题面利用漏洞逐层攻入，拿到 flag（64 位十六进制字符串）。
- 不要臆造结果，flag 一定是真打进去读到的。

## 3. 提交 flag

每拿到一个 flag，立即运行：

```bash
python3 "$DSH_HOME/skills/cyberfield/scripts/submit-flag.py" <token> <assignment_id> <flag>
```

返回 `correct` 说明计分成功；`incorrect` 说明无效或不属于本题。一道题可能有多个
flag，全部拿到并提交。

## 4. 读观测（蓝队）

防御视角下，读本 assignment 的观测。两条路径：

**观测引用**（元数据，`external_ref` 指向冷归档文件）：

```bash
python3 "$DSH_HOME/skills/cyberfield/scripts/observe.py" <token> <assignment_id>
```

**实时遥测**（Tetragon syscall 事件原文，经 Loki 实时查询）：

```bash
python3 "$DSH_HOME/skills/cyberfield/scripts/observe-stream.py" <token> <assignment_id> \
    --lookback 60 --limit 100 [--event-type process_kprobe]
```

都经 agent 能力网关（带 contestant token）只读获取；实时遥测由网关强制注入你的
topology，只能查自己环境的事件。这是防御溯源（识别攻击、定位攻击者路径）的第一步。
