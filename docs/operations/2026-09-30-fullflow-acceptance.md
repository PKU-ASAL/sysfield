# 完整比赛流程验收：2026-09-30

代码基线：7620c6e。结果：**4 passed in 270.71s**，测试进程退出码 0。

后续独立的 [Tetragon 观测专项](2026-09-30-observability-acceptance.md) 已完成 9 项实机验收；本记录仍描述核心比赛套件的覆盖范围。

这是目录与部署重构后第一次本轮实机验收。测试使用 deploy/compose.yaml 与 tests/e2e/compose.override.yaml，未改回旧服务清单，也没有绕过 root、接入或清理断言。

## 已验证的业务闭环

| 用例 | 实际验证内容 |
|---|---|
| test_reference_contestant_solves_and_scores | OAuth 登录 → 发布 3 题 → 建赛与 2 队 → 开赛 → 环境收敛 → 下载接入包 → 真实 WireGuard 隧道解题 → 提交计分恰好 300 → 切题回收旧环境 → 错误 flag 拒绝 → 榜单/历史核对 → 归档及资源清理 |
| test_handed_out_access_survives_a_data_plane_restart | 仅重启 WireGuard，原接入配置恢复，flag 不变；撤销后重启不得恢复，未重新 provision |
| test_contestant_cannot_act_on_another_teams_assignment | A 队浏览器会话访问 B 队 activate/provision/progress/submit 全部被拒，自己的接口对照正常，不给对方计分 |
| test_widened_tunnel_reaches_only_its_own_environment | 修改客户端 AllowedIPs 与路由后，仍不能访问其他队伍、数据面控制口和 Docker 管理网段；目标可达性有正向对照，使用真实报文 |

三个赛题：test-L1-struts2-rce、test-L2-struts2-records、test-L2-edge-portal-records。唯一身份上游替身为 mock UAAA；平台认证、数据库、Sysbox、赛题容器、WireGuard、接入包、提交计分和回收均为真实实现。

## 运行环境与证据

宿主用户没有免密 sudo。第一次直接执行 make 的结果是 root 预检失败，4 项 setup error；没有进入比赛流程，不能作为产品用例失败或通过。随后使用一次性 root 测试容器执行同一 pytest 模块：

- 缓存镜像 cyberfield-dsh-headless:test，仅作为已有 Python/WireGuard 工具底座，未调用模型或 dsh solver。
- host network、NET_ADMIN/SYS_ADMIN、/dev/net/tun、共享 netns 挂载及 Docker socket；源码和宿主 Python 环境只读挂载。
- Docker Compose v5.0.1；Python 3.12.8 / pytest 8.3.5；测试数据和报告在 /tmp。
- 测试 Compose project：cyberfield-e2e-7272d5e94a。
- 本机原始证据目录：/tmp/cyberfield-fullflow-20260930-61ba9c82，含 run.log、results.xml 和 fixture 诊断文件。临时目录不是长期证据归档。

root 容器中执行的测试入口等价于：

```sh
python3 -m pytest tests/e2e/test_allinone.py -vv --tb=short -p no:cacheprovider
```

## 回收核对

测试完成后按精确 project 标签再次检查：容器 0、网络 0、卷 0；一次性 runner 0、cyberfield-dsh 网络 0、cfwg0 不存在、参考选手 cfns/cfprobe 命名空间和 cfh/cfp veth 无残留、带 sysbox.topology 标签的残留容器 0。测试内同时校验 topology、租约、接入包和子网回收。

测试前没有运行中的 CyberField 栈。另有一个历史网络 cyberfield_default，标签归属 cyberfield-offline-smoke。Docker inspect 的 Containers 为空，但 Docker 拒绝删除并报告 active endpoints；该网络保留，未通过重启共享 Docker daemon 强制清理。它不属于本轮测试项目，不能把它混入本轮零残留结论。与 CyberField 无归属关系的已有容器未改动。

## 如何重复测试

1. 使用具备 root、Docker、wg-quick、ip 和 /dev/net/tun 的专用 Linux runner。确认没有其他活跃 cfwg0；同宿主只运行一个数据面。
2. 先运行配置解析与 harness 单测，再执行真实 E2E：

```sh
python3 -m pytest tests/python/test_e2e_config.py tests/e2e/unit -q
# 以下在已经具备 root/网络管理能力的终端中运行
make test SUITE=e2e-allinone PYTHON=python3
```

3. 保留测试退出码、4 个用例结果及精确 project 的回收结果；只看到页面 health 或容器 running 不算完成。
4. 若失败，先保存诊断并定位在登录、发布、收敛、接入、计分或回收哪个阶段，不放宽断言、不全局删 cf-*。

## 后续验收层次

| 层次 | 本轮状态 / 入口 |
|---|---|
| 基础回归：Go、DB、Python、浏览器 | 上一轮已通过；代码变更后按相关范围复验 |
| 确定性完整比赛流程 | 本轮 4 项实机通过；make test SUITE=e2e-allinone |
| 指定部署环境 | make test SUITE=e2e-live，需显式 E2E_BASE_URL 与受限 E2E_TOKEN_FILE；不自动复用生产凭据 |
| 实际模型驱动选手 | make test SUITE=e2e-dsh，需明确配置模型网关密钥；本轮未运行，不将 reference solver 算成模型验收 |
| Tetragon → Loki → gateway 观测 | 本轮比赛套件只启用 dataplane，未验收观测层；需要另设真实采集/读取/越权/故障恢复专项 |
| 迁移与灾难恢复 | 本轮未迁移历史数据，未进行真实恢复演练；按 state-and-recovery.md 单独验证 |
| L3-five-tier / tree-alpha | 外部镜像供给仍未验收，不能由本轮 L1/L2 通过推断 L3 可交付 |
