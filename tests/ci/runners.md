---
title: CI runner 运维
description: runner 的连接、更新与故障处理。
---

# 运行与维护 runner

> **WIP**：本页随 CI 接入持续修订，服务器派发和分支保护尚未验收；以 `.gitea/workflows` 中的工作流文件为准。

Runner 主动连接 Forgejo，领取匹配标签的 job。维护 runner 时，需要分别确认连接、执行环境和任务结果：服务进程存在，只能证明进程在运行。本页说明普通 CI 的配置方式及真实 E2E 的资源边界。

## 分开普通 CI 和真实环境

| 执行资源 | 工作负载 | 环境要求 |
| --- | --- | --- |
| 普通 CI VM | 构建、单测、数据库服务、浏览器和文档 | Docker job 容器；容量按 CPU、内存和磁盘评估 |
| 独立 E2E 环境 | Sysbox、WireGuard、Tetragon 和多宿主回归 | 明确归属、独占执行；前置条件见[E2E 地图](../../tests/e2e/README.md) |

物理宿主已有业务服务时，用 VM 容纳 CI 的 Docker、磁盘和网络。VM 的 NAT 仍允许出站访问；它不自动隔离内网，也不自动适合执行任意不可信 PR。允许哪些来源的任务运行，需要结合 Forgejo 权限和网络边界决定。

普通 runner 不需要宿主执行标签，也不需要向 job 挂载 Docker socket。runner 服务账号访问 VM 内 Docker，实际具有管理该 VM 的高权限；不要把物理宿主 Docker socket 或业务目录挂进 VM。

## 准备和配置普通 runner

先准备 VM、SSH 管理入口、Docker 和服务账号，再安装固定版本的 Forgejo Runner。按[官方安装说明](https://forgejo.org/docs/v15.0/admin/actions/installation/binary/)验证发行签名，并由已安装二进制生成默认配置：

```sh
forgejo-runner --version
forgejo-runner generate-config > config.default.yaml
```

保留默认配置作为该版本的字段参考，再调整标签、并发、超时、缓存和容器限制。不要把 Forgejo 服务端版本当作 runner 版本；配置格式也应与安装的 runner 一致。

2026-11-20 配置的普通 VM 使用 8 vCPU、16 GiB 内存和 200 GiB 虚拟磁盘；Runner 为 13.2.2，标签为 `sysfield-ci`，执行镜像固定 digest。并发为 2，job 超时 45 分钟，每个 job 容器限制 4 CPU、6 GiB 内存和 1024 PIDs。这是起步配置，不是容量承诺；服务容器和缓存还会消耗额外资源。

[官方标签说明](https://forgejo.org/docs/v15.0/admin/actions/configuration/)定义了 `标签:docker://镜像` 的映射。数组形式的 `runs-on` 要求 runner 满足所有标签，第一个标签决定执行平台。标签表达执行能力，不提供授权或安全隔离。

## 连接 Forgejo

先确认页面提供的是哪种凭据。旧流程提供注册令牌，由 `register` 换取连接身份；新版页面直接提供 UUID 和 Token，使用 `server.connections` 配置。不要把新版 Token 传给旧注册命令。新版流程见[官方注册说明](https://forgejo.org/docs/latest/admin/actions/registration/)。

当前普通 runner 使用 UUID 和文件形式的 Token。由管理员配置服务器地址和 UUID，Token 存在独立文件中，权限为 `0600`，仅 runner 账号可读。不要将 Token 写入仓库、命令历史、示例或诊断输出。

该部署的文件约定如下，实际主机、UUID 和镜像 digest 记录在私有部署清单中：

| 位置 | 用途 |
| --- | --- |
| `/etc/forgejo-runner/config.yaml` | 标签、资源限制、连接及 Token 文件引用 |
| `/var/lib/forgejo-runner/connection-token` | 连接凭据 |
| `/var/lib/forgejo-runner` | runner 状态及工作目录 |
| `/var/cache/forgejo-runner` | 缓存 |
| `forgejo-runner.service` | 以 runner 账号运行的 systemd 服务 |

完成配置并确认凭据权限后，在 CI VM 内执行：

```sh
sudo systemd-analyze verify /etc/systemd/system/forgejo-runner.service
sudo systemctl daemon-reload
sudo systemctl enable --now forgejo-runner
sudo systemctl status forgejo-runner --no-pager
```

在 Forgejo 页面确认 runner 声明成功、标签正确，并检查日志中是否开始轮询。初次验收还必须运行一个服务器派发的任务；本地 `exec` 成功不能证明 checkout、服务端鉴权或结果上报成立。

## 验证隔离和执行能力

普通容器 smoke 应检查基础工具、Git 服务连通性、资源限制以及不存在 Docker socket 和凭据挂载。本地 `forgejo-runner exec` 与 daemon 的配置行为不同：13.2.2 的本地执行需要显式传入 `--container-daemon-socket -`，不能仅依赖 daemon 的 `container.docker_host: "-"`。

再通过服务器派发验证真实工作流需要的 Actions、私有仓库检出、数据库 service 网络、缓存写入与命中、失败状态回传和报告获取。缓存不是通过证据；缺少缓存时检查仍应能正常执行。

真实 E2E 另行验收：一台执行宿主只能运行一组真实套件。单个 runner 的 capacity 为 1，不能阻止其他 runner 进程或人工命令并行；宿主级互斥和运行前归属检查也要覆盖这些入口。普通 CI VM 当前不承担这类验收。

## 排查等待和失败

先确认任务是否被领取，再检查执行阶段，避免把基础设施问题当作业务回归。

| 现象 | 先检查 |
| --- | --- |
| Job 一直等待 | runner 是否在线、标签是否全部匹配、容量是否已占满 |
| 服务启动但无法连接 | 实例地址、TLS、UUID/Token 配对及文件权限；不要打印 Token |
| Checkout 或 Actions 下载失败 | job 容器的 DNS、出站网络、仓库授权和 Actions 来源 |
| 数据库连接失败 | service 健康、job 所在网络、连接地址和凭据是否一致 |
| 容器被终止 | 内存、PIDs、磁盘和超时；同时检查服务容器资源 |
| 本地通过、服务器失败 | 实际提交、执行用户、配置、事件上下文和网络差异 |

在 VM 内查看服务状态和日志；分享日志前脱敏：

```sh
sudo systemctl show forgejo-runner -p ActiveState -p SubState -p NRestarts
sudo journalctl -u forgejo-runner --since '15 minutes ago' --no-pager
df -h
sudo docker system df
```

升级前停止接收新任务并等待在途任务结束，记录原二进制版本、镜像 digest 和配置。新版本重新验证连接及 smoke 后再恢复调度。清理磁盘时先确认资源归属，不在共享宿主执行全局 prune；真实套件的清理按[安全清理范围](../README.md#安全清理范围)执行。
