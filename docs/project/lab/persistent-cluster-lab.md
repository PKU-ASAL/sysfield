---
title: 持久集群 lab 计划
description: 1 台控制面加 2 台 worker 的长期 Firecracker 集群，用于演示与人工验收的实施计划。
---

# 持久集群 lab 计划

**目标：** 在宿主机上用 Firecracker 搭一个**长期保留**的小集群（1 台控制面 + 2 台 worker，另有 1 台 worker 先关机待扩容）。控制面按运维文档在虚拟机里部署，宿主机浏览器能直接访问前端；赛事管理的各步骤用 API 与 `./sysfield` 自动化，跑完**不回收**，需要时一条命令归档与销毁。

**定位：** 第三层验证，用于演示与人工验收，不是日常回归。它与[两条 elastic E2E](../../../tests/e2e/elastic.md) 共用同一批阶段函数，但生命周期相反：E2E 跑完销毁，lab 跑完保留。

**架构：** 新增 `tests/e2e/lab/` 包：`config.py`（集群配置与校验）、`cluster.py`（持久生命周期，复用 `DebugfsGuestDisks`、`GuestShell`、`LocalLauncher`，**不在退出时销毁**）、`control_plane.py`、`remote_stack.py`（让 `dynamic_flows.py` 的阶段函数经 ssh 与 `cp` 工作）、`play.py`、`shots.py`、`cli.py`。状态放 `/data01/sysfield-lab/<name>/`。不改产品代码，不改现有两条 E2E 的行为。

**入口：只用回环 HTTP。** 浏览器访问 `http://127.0.0.1:39888`，不做 TLS、不改 hosts、不装证书。产品只接受 HTTPS 或回环 HTTP 的 `SYSFIELD_AUTH_ORIGIN`（`configenv/origin.go`），回环是最少改动的合规选择，也让任何能做端口转发的环境都能复用。`cp` 里在前端容器之前放一层**只监听回环的 nginx**，用生产的审计配置去掉 TLS 部分，所以选手与平台的交互审计在 lab 里同样可查：

```
浏览器 ──ssh -L──▶ cp:127.0.0.1:39888 (lab-entrance nginx，写审计日志)
                          └──▶ 127.0.0.1:39889 (web 容器) ──▶ api / gateway
```

从宿主机访问：`ssh -N -L 39888:127.0.0.1:39888 worker@10.203.254.5`；从别的机器经宿主机跳转（`-J`）。管理员口令只在 `cp` 的 `/opt/sysfield/.env`，由 lab 命令写到宿主机 0600 私有文件，不打印。

---

## 已核实的前提

| 事实 | 来源 |
| --- | --- |
| 宿主机 8 核、31 GiB（可用约 20 GiB）、`/data01` 剩 714 GiB（根文件系统只剩 59 GiB，**不能放盘**）、KVM 可用、Firecracker 1.15.1 | `nproc`、`free`、`df` |
| 桥 `sfw-br01` 为 `10.203.254.0/28`，宿主机是 `.1`，worker 用 `.2` 到 `.4`；**宿主机本来就在桥上** | `ip addr` |
| `LocalLauncher.start` 已用 `start_new_session=True`，Firecracker 不是 pytest 的子进程组；“跑完就销毁”来自 `WorkerLab.__exit__` 与 `provision` 失败清理 | `firecracker_host.py:49`、`lab.py:__exit__` |
| `DebugfsGuestDisks.build` 写入 hostname、machine-id、SSH host key、管理公钥、第二块盘（ext4、卷标、卷标记文件） | `firecracker_host.py:153` |
| `validate_specs` 限制 **1 到 3 个 worker 且名字必须匹配 `worker-*`**；控制面 guest 不能直接用 | `workers.py:validate_specs` |
| guest 没有出站网络，镜像靠 `docker load` 预装 | `guest.py:load_image` |
| 控制面镜像约：Prometheus 275 MB、Grafana 478 MB、Loki 106 MB、Postgres 451 与 294 MB、后端各服务另计，合计约 2.5 GB | `docker image inspect` |
| 根盘默认 16 GiB，观测盘 8 GiB | `lab.py:ROOT_DISK_BYTES` |

## 容量预算

开满：控制面 4 GiB + worker 3 × 4 GiB = 16 GiB。阶段 0 实测：四台 guest 同时在线时宿主机可用内存约 15.3 GiB，控制面在 4 GiB guest 里稳定运行。但宿主机 swap 已接近用满（来自其他进程），所以 `lab status` 与 `lab play` 起步时要做**内存哨兵**：可用内存或 swap 余量低于阈值就拒绝继续并说明，不自行降规格。

## 文件结构

| 文件 | 责任 |
| --- | --- |
| `tests/e2e/lab/__init__.py` | 包标记 |
| `tests/e2e/lab/config.py` | `ClusterConfig`：名字、桥、四台 guest 的地址、规格、制品摘要、状态目录；校验；读写 `lab.json` |
| `tests/e2e/lab/cluster.py` | `Cluster`：`up()`、`down()`、`status()`、`destroy()`；用现有 provider 起 guest，但**不挂退出销毁**；记录进程身份到 `lab.json` |
| `tests/e2e/lab/control_plane.py` | 在 `cp` guest 里按运维文档部署：投送仓库快照与镜像、`./sysfield init`、`up`、`doctor`、`worker bundle` |
| `tests/e2e/lab/remote_stack.py` | `RemoteStack`：实现 `dynamic_flows` 用到的栈接口，经 ssh 在 `cp` 内执行 |
| `tests/e2e/lab/play.py` | 分阶段剧本与检查点（`checkpoints.json`） |
| `tests/e2e/lab/shots.py` | Playwright 截图，按阶段存档 |
| `tests/e2e/lab/cli.py` | `python -m tests.e2e.lab …`：`up/status/play/shots/archive/down/destroy` |
| `tests/e2e/unit/test_lab_config.py`、`test_lab_cluster.py`、`test_lab_play.py` | 无需 KVM 的单元测试 |
| `docs/…` | `tests/e2e/reports/persistent-lab.md`（报告）与 `tests/e2e/README.md` 入口 |

---

## 阶段 0：先回答三个未知（已完成）

目的是在投入前证伪最大的风险。结论如下。

| 问题 | 结论 |
| --- | --- |
| 控制面能否在 4 GiB 的 Firecracker guest 里稳定运行 | 能。按文档部署的控制面稳定运行，无 OOM、无内核报错 |
| 宿主机内存是否够四台 | 可用约 15.3 GiB，够；swap 已满，需要哨兵（见容量预算） |
| 投送仓库的方式 | `git archive` 经 stdin 解包即可。没有 `.git`，`worker bundle` 的 release 写为 `unknown`，在报告里注明 |
| dsh 容器能否从宿主机访问 lab 网段 | TCP 路径可达；UDP WireGuard 数据面要等 worker 部署后才能验证，**未验证** |
| 入口形态 | 原先试过 `http://10.203.254.5:39888`，被产品拒绝（正确）；TLS 方案对浏览器信任配置过重；定为回环 HTTP 加回环审计 nginx，已在 spike 里验证登录、会话、CSRF、审计头不外泄、审计行带管理员 id |

阶段 0 暴露并已合并的缺口：guest 没有 GNU make（已写进前置）；`./sysfield up` 需要网络（已加 `--offline`）。

## 阶段 1：持久的 guest 生命周期

### Task 1.1：`ClusterConfig`

**Files:**
- Create: `tests/e2e/lab/__init__.py`、`tests/e2e/lab/config.py`
- Test: `tests/e2e/unit/test_lab_config.py`

- [ ] **Step 1: 写失败的测试**

```python
import pytest
from tests.e2e.lab.config import ClusterConfig, Guest

def sample(**over):
    base = dict(name="lab1", state_root="/data01/sysfield-lab", bridge="sfw-br01", netmask="255.255.255.240",
                host_address="10.203.254.1",
                guests=[Guest("cp", "control", "10.203.254.5", "02:00:00:00:00:05", "sfw-tap05", 4, 4096, 40 << 30, 0),
                        Guest("worker-a", "worker", "10.203.254.2", "02:00:00:00:00:01", "sfw-tap01", 4, 4096, 16 << 30, 8 << 30),
                        Guest("worker-b", "worker", "10.203.254.3", "02:00:00:00:00:02", "sfw-tap02", 4, 4096, 16 << 30, 8 << 30),
                        Guest("worker-c", "worker", "10.203.254.4", "02:00:00:00:00:03", "sfw-tap03", 4, 4096, 16 << 30, 8 << 30)],
                deferred=["worker-c"])
    return ClusterConfig(**{**base, **over})

def test_a_valid_cluster_round_trips_through_lab_json(tmp_path):
    config = sample(state_root=str(tmp_path))
    config.validate()
    config.save(tmp_path / "lab.json")
    assert ClusterConfig.load(tmp_path / "lab.json") == config

def test_exactly_one_control_guest_and_unique_addresses_taps_macs():
    for bad in (dict(guests=[g for g in sample().guests if g.role != "control"]),):
        with pytest.raises(ValueError, match="one control"):
            sample(**bad).validate()
    dup = sample(); dup.guests[1] = Guest(*(dup.guests[1].__dict__[k] if k != "address" else "10.203.254.5" for k in dup.guests[1].__dict__))
    with pytest.raises(ValueError, match="unique"):
        dup.validate()

def test_deferred_must_name_workers_and_leave_one_running():
    with pytest.raises(ValueError, match="deferred"):
        sample(deferred=["cp"]).validate()
    with pytest.raises(ValueError, match="deferred"):
        sample(deferred=["worker-a", "worker-b", "worker-c"]).validate()

def test_memory_budget_is_stated_and_checked():
    assert sample().total_memory_mib() == 4 * 4096
    with pytest.raises(ValueError, match="memory"):
        sample().validate(host_free_mib=8000)
```

- [ ] **Step 2: 运行，确认失败**

Run: `python3 -m pytest tests/e2e/unit/test_lab_config.py -q`
Expected: FAIL（`ModuleNotFoundError: tests.e2e.lab`）

- [ ] **Step 3: 实现**

`Guest`（`name, role, address, mac, tap, vcpu, memory_mib, root_bytes, observation_bytes`）与 `ClusterConfig`（`name, state_root, bridge, netmask, host_address, guests, deferred`），`validate(host_free_mib=None)`：恰好一个 `control`、其余 `worker`；地址、MAC、tap、名字各自唯一；名字匹配 `[a-z][a-z0-9-]{1,30}`；地址是私网；`deferred` 只能是 worker 且至少留一个运行；传入 `host_free_mib` 时要求 `total_memory_mib()` 的运行中部分不超过它的 85%。`save` 以 0600 写 JSON，`load` 校验 schema 版本。

- [ ] **Step 4: 运行，确认通过；提交**

```bash
git add tests/e2e/lab tests/e2e/unit/test_lab_config.py
git commit -m "test(e2e): 持久 lab 的集群配置与校验"
```

### Task 1.2：不随退出销毁的 `Cluster`

**Files:**
- Create: `tests/e2e/lab/cluster.py`
- Test: `tests/e2e/unit/test_lab_cluster.py`

- [ ] **Step 1: 写失败的测试**（用假的 provider、launcher，不需要 KVM）

```python
def test_up_records_every_started_process_and_never_stops_them_on_exit(tmp_path, fake_env):
    cluster = Cluster(config_for(tmp_path), providers=fake_env.providers)
    cluster.up()
    state = json.loads((tmp_path / "lab1" / "state.json").read_text())
    assert {g["name"] for g in state["guests"]} == {"cp", "worker-a", "worker-b"}   # worker-c is deferred
    assert all(g["pid"] and g["start_ticks"] for g in state["guests"])
    cluster.close()                              # leaving the process must not stop a guest
    assert fake_env.stopped == []

def test_up_twice_is_idempotent_and_adopts_only_owned_running_guests(tmp_path, fake_env):
    ...
def test_down_stops_only_processes_it_owns_and_keeps_the_disks(tmp_path, fake_env): ...
def test_destroy_needs_the_exact_name_and_removes_the_disks(tmp_path, fake_env): ...
def test_a_recycled_pid_is_never_signalled(tmp_path, fake_env): ...
def test_boot_starts_the_deferred_worker_later(tmp_path, fake_env): ...
```

- [ ] **Step 2: 运行，确认失败**

- [ ] **Step 3: 实现**

用 `FirecrackerProvider` 的盘与进程逻辑，但**不使用** `WorkerCluster.__exit__`：`up()` 逐个 `provision`，把 `owner.json` 的 `pid`、`start_ticks`、`config` 汇总到 `state.json`（0600）；`down()` 对每个记录先 `LocalLauncher.owns(...)` 再 `stop`，盘保留；`up()` 对已有 `state.json` 的 guest：进程还在且 `owns` 为真则**接管**，否则用保留的盘**重新启动**（不重建盘）；`destroy(name)` 要求传入的名字等于 lab 名，先 `down` 再删盘和状态目录。`validate_specs` 不用，改用 `ClusterConfig.validate`（避开 1 到 3 个 worker 的限制）。

- [ ] **Step 4: 运行，确认通过；提交**

### Task 1.3：`lab up/status/down` 的命令行

**Files:** Create `tests/e2e/lab/cli.py`、`tests/e2e/lab/__main__.py`；Test `tests/e2e/unit/test_lab_cli.py`

- [ ] **Step 1: 写失败的测试**：`status` 对没有 `state.json` 给出明确提示；`destroy` 不带 `--yes-destroy <name>` 时拒绝并且什么都不删；`up` 缺少 `lab.json` 时给出创建方式。
- [ ] **Step 2 到 4:** 实现、测试、提交。

### Task 1.4：真实启动 `up` 并保持

- [ ] **Step 1: 创建网络和 tap**（需要维护者用 sudo 操作，自动化不执行）：按 `prepare-network.py` 的方式补 `sfw-tap05`；
- [ ] **Step 2:** `python -m tests.e2e.lab up --config /data01/sysfield-lab/lab1/lab.json`，确认四个 guest 中三个起来、SSH 可达、观测盘挂载在 worker 上、`cp` 的根盘 40 GiB；
- [ ] **Step 3: 杀掉 python 进程，确认 guest 仍在运行**（这是和现有 E2E 最本质的区别，必须真实验证）；
- [ ] **Step 4:** `down` 后 `up` 恢复，盘与身份不变。

**阶段 1 完成条件：** 持久、可恢复、孤儿安全；单元测试通过；真实验证了 Step 3 与 4。

---

## 阶段 2：控制面按运维文档部署

### Task 2.1：`control_plane.py`

**Files:** Create `tests/e2e/lab/control_plane.py`；Test `tests/e2e/unit/test_lab_control_plane.py`

- [ ] **Step 1: 写失败的测试**（假 `GuestShell` 记录命令）：
  - 投送：`git archive` 的 tar 经 stdin 解到 `/opt/sysfield`，**不经命令行传内容**；
  - 命令序列**逐字**等于 `distributed.md` 的短路径：`./sysfield init --mode control --origin http://127.0.0.1:39888 --data-dir /data/sysfield --image … --web-image …`，随后把 web 端口改到 39889，并起回环审计 nginx（配置见下），`./sysfield config-check`，`./sysfield up`，`./sysfield doctor`；
  - `.env` 里没有任何密钥出现在命令行或日志；
  - `worker bundle --control-url http://10.203.254.5:39882 --output …` 之后把包交给每台 worker。
- [ ] **Step 2 到 4:** 实现、测试、提交。`SYSFIELD_AUTH_ORIGIN` 设成 `http://127.0.0.1:39888`，与浏览器经端口转发看到的地址一致，登录的 `Origin` 与 CSRF 校验走真实路径。

### Task 2.2：worker 的部署同样走文档

- [ ] 复用 `worker init`、`worker preflight`、`worker up`、`worker add --from -`（经 ssh 管道，令牌不落盘）。观测盘的卷标识来自 `guest.json`（`observation_volume_id`）。
- [ ] 测试：命令序列与 `distributed.md` 一致。

### Task 2.3：真实部署并验证

- [ ] **Step 1:** `python -m tests.e2e.lab deploy`；
- [ ] **Step 2:** 经端口转发 `curl http://127.0.0.1:39888/health`；`./sysfield doctor` 全绿；`worker list` 看到两台 active；
- [ ] **Step 3:** 记录首个管理员的登录方式（`LOCAL_ADMIN_PASSWORD` 在 `cp` 的 `.env` 里，**由 lab 命令写到宿主机私有文件 0600，不打印**）；
- [ ] **Step 4:** 重启 `cp` guest，确认服务自恢复（`restart: unless-stopped`）。

**阶段 2 完成条件：** 一套**按文档部署的**真实控制面；`./sysfield init` 与 `doctor` 在真实环境第一次被验证。

---

## 阶段 3：远程栈，让现有阶段函数能用

### Task 3.1：盘点 `dynamic_flows` 对栈的依赖

- [ ] **Step 1:** `grep -n "stack\.\|run\.stack" tests/e2e/support/dynamic_flows.py | sed 's/.*\(stack\.[a-z_]*\).*/\1/' | sort | uniq -c`，得到方法清单（预期：`room`、`worker_table`、`add_worker`、`prom_query`、`prom_alerts`、`blackbox`、`worker_stack`、`audit_text/records`、`container_started_at`、`cordon_worker`、`retire_is_refused`、`capture_prometheus`…）。
- [ ] **Step 2:** 把清单写进 `RemoteStack` 的接口注释，逐项标注**远程实现方式**（ssh 到 `cp` 执行、HTTP 到 `cp`、ssh 到 worker）。**这一步决定工作量，写完先给维护者看。**

### Task 3.2：`RemoteStack`

- [ ] 每个方法先写测试（假 `GuestShell`），再实现。关键差异：
  - `prom_query`：直接 HTTP 到 `http://10.203.254.5:9090`（要在 `cp` 里把 Prometheus 端口发布到管理地址，**这是部署差异，写进报告**）；
  - 审计：生产里审计在最外层 nginx；lab 里在 `cp` 起只监听回环的同一份审计 nginx（`deploy/nginx/competition.conf.example` 去掉 TLS），日志 `/var/log/lab-nginx/sysfield-audit.log` 经 ssh 读取；
  - `container_started_at`：`ssh cp docker inspect`；
  - `worker_stack(name,"stop"|"start")`：ssh 到该 worker。
- [ ] 不改 `dynamic_flows.py` 的断言；若某个阶段函数直接用了宿主机本地路径，先**提取成栈方法**，再让两种栈各自实现，并保证现有两条 E2E 单元测试不变。

**阶段 3 完成条件：** `dynamic_flows` 的每个阶段函数既能跑在 `ElasticStack` 上，也能跑在 `RemoteStack` 上；现有 `pytest tests/e2e/unit` 全绿。

---

## 阶段 4：分阶段剧本与检查点

### Task 4.1：`play.py`

- [ ] 阶段与检查点（每个阶段幂等、可单独重跑，完成后写 `checkpoints.json` 并截图）：

| 阶段 | 内容 | 通道 |
| --- | --- | --- |
| `content` | 导入赛题、建赛、建队伍、配置遥测、开赛 | 管理 API 与 `./sysfield scenario` |
| `detection` | `detector up` 与 `publish`，设置 B 榜发布方 | `./sysfield detector` |
| `play` | dsh 解题、提交 flag、A 榜、B 榜更新 | 宿主机 dsh 加 API |
| `pressure` | 资源告紧，一队等待；开 `worker-c`，`worker add`，等待的环境被承接 | `./sysfield worker` |
| `ops` | `require` 与 `avoid` 重置、SLA、探测失联 | API 与 `./sysfield` |
| `stop-here` | **不归档**，平台继续运行 | |

- [ ] 测试：阶段顺序、重跑幂等（已完成的检查点跳过并说明）、中途失败时检查点不写入。
- [ ] **剧本里用到的断言复用 `dynamic_flows`**，不再写第二份。

### Task 4.2：真实运行 `play`，在宿主机浏览器里核对

- [ ] 每个阶段结束后，**人工**在浏览器看对应页面一眼（总览、A 榜、B 榜、环境页、SLA 页、选手端），确认和 API 数据一致；把发现的前端问题记录，不在这个 PR 修。

---

## 阶段 5：截图

### Task 5.1：`shots.py`

- [ ] 用 `apps/match` 已有的 Playwright，经回环端口转发（无需处理证书），登录管理员与一个选手，按检查点保存 PNG 到 `<state>/shots/<阶段>/`。
- [ ] 测试：文件命名、登录失败时给出明确错误、**截图里不得出现令牌**（页面上显示令牌的地方先隐藏或跳过，写进限制）。
- [ ] 注意：截图是只读的，**不替代人工点击**。

---

## 阶段 6：收尾命令

### Task 6.1：`archive` 与 `destroy`

- [ ] `archive`：调用真实归档接口，等待所有 worker 释放（清单为空），**保留 VM 与数据**；
- [ ] `down`：停 guest，保留盘；`destroy --yes-destroy <name>`：删除全部；
- [ ] 测试：`destroy` 名字不符不动；`archive` 在仍有未释放资源时报告而不是成功。

---

## 阶段 7：报告与入口

- [ ] 写 `tests/e2e/reports/persistent-lab.md`（思路、拓扑、阶段、与两条 E2E 的关系、容量预算的实测数字、已知差异：`git archive` 而非 checkout、审计 nginx 与 Prometheus 端口发布、没有出站网络、dsh 在宿主机）。
- [ ] `tests/e2e/README.md` 加入口；变更记录一行；`pnpm check:docs`。
- [ ] 验收记录写**真实运行的日期、提交、各阶段耗时、遇到的问题**；未验证的不写成事实。

---

## 风险与停止条件

| 风险 | 怎么发现 | 怎么办 |
| --- | --- | --- |
| 控制面在 guest 里不稳定（OOM、内核问题） | Task 0.1 | **停下汇报**，不继续 |
| 内存余量不足 | Task 0.1 Step 5 | **停下汇报**，由维护者决定降规格 |
| dsh 容器到 `10.203.254.x` 不通 | Task 0.3 | 给 dsh 容器加路由或改在 worker 上跑，先汇报 |
| `dynamic_flows` 里有隐含的本地路径假设 | Task 3.1 | 提取为栈方法，不复制阶段函数 |
| Playwright 登录需要的 cookie 与前端的 CSRF 流程 | Task 5.1 | 走真实登录页，不绕过 |
| 宿主机重启后桥和 tap 消失 | 阶段 1 | 沿用 `prepare-network`，需要 sudo，**由维护者执行** |
| 与别的真实栈套件抢宿主机 | 一直 | 与规则一致：先检查空闲，lab 运行期间**其他真实栈测试不能跑**，在报告里写明 |
