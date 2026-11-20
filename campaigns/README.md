# 赛题目录

`campaigns/scenarios/` 下的目录就是赛题身份。目录名同时表达难度、主题和生命周期，不再有独立的短名表。

```text
campaigns/scenarios/
├── prod/     已验收，可用于正式比赛；`scenario templates` 与 `import --all` 只认这一层
├── test/     开发中、后端变体、冒烟与回归用题；可显式 import，默认不是模板
└── archive/  已退役；只保留用于复现，不参与导入、预检或建赛
```

## 命名

```text
L<难度>-<主题>[-<后端变体后缀>]
```

| 部分 | 规则 |
| --- | --- |
| `L<难度>` | 必须等于 `metadata.yaml` 的 `difficulty`，取值 `L0`–`L5` |
| 主题 | 小写 kebab-case，稳定、可读 |
| `-vm` | 同一主题的 Firecracker 后端变体 |
| `-mixed` | 同一主题的混合后端变体 |
| `-vN` | 仅出现在 `archive/`，标记已被替换的上一代 |
| `-backup` | 保留版本的名称后缀；不改变所在 tier 的导入、预检或模板行为 |

不再使用的旧前缀：`test-`、`vm-test-`、`mixed-test-`、`archive-`。它们曾经分别表示"用途"和"后端"，现在由目录层级和 `substrate` 字段表达。

`L5-port-customs-backup` 保留在 `prod/`，仍是正式模板；`L3-logistics-recovery-backup`
保留在 `test/`，需要显式导入。`-backup` 不等于退役或禁用；真正退役仍需移入 `archive/`。
目录改名须同步制品清单、当前命令示例与测试引用；已发布 revision 和已有比赛 ID 不变。

一个 tier 内同名目录只能存在一个。`prod/` 与 `test/` 之间不能有同名目录：晋级是移动，不是复制。

## 生命周期

```text
   新题 / 测试用题                   预检 + 真实栈验收通过
    test/<name>  ─────────────────▶  prod/<name>
         │                                 │
         │ 放弃                            │ 被新版替换 / 明确退役
         ▼                                 ▼
       (删除)                     archive/<name>[-vN]
```

进入 `prod/` 需要同时满足：

1. `metadata.yaml` 完整：`task_low`、`contestant_view`、`contestant_observation`、`substrate` 非空。
2. `scripts/scenario-requirements.json` 有对应条目，且 `hcl_sha256` 与当前 HCL 一致。
3. 在目标宿主通过 `SYSFIELD_PREFLIGHT_HOST=local ./sysfield scenario preflight --dir campaigns/scenarios/prod/<name>`。
4. 真实栈完成 Apply → ready → flag 提交 → 观测归档 → 清理无残留。

退役用 `git mv` 移进 `archive/`，不删除。已发布 revision 按 revision ID 绑定比赛，移动目录不影响历史比赛、成绩或观测。

## `metadata.yaml`

平台只解析顶层字符串字段。与发布强相关的只有四个：

| 字段 | 平台行为 |
| --- | --- |
| `task_low` | 必填且非空；缺失拒绝发布 |
| `substrate` | 若存在，必须是 `docker`、`firecracker`、`libvirt` 或 `mixed` |
| `contestant_view` | `full` 或 `entry-only`；缺失或未知值拒绝发布 |
| `contestant_observation` | `assignment` 或 `admin-only`；同上 |

`name` 是显示名，可重复、可修改，**不是身份**。身份只由目录名决定。

仓库侧额外约定（`prod/` 必填，`test/` 可选）：

```yaml
state: prod              # 必须与所在目录一致
owner: fwh               # 原题负责人
validated_at: 2026-11-20 # 真实栈验收日期
validated_by: <验收人>
validated_on: docker     # 实际验收的宿主后端
```

`tests/python/test_scenario_preflight.py` 会校验：目录名前缀与 `difficulty` 一致、`substrate` 合法、`state` 与目录层级一致、`prod/` 下每个 bundle 都有 catalog 条目、`archive/` 下没有任何 catalog 条目。

## 制品清单

`scripts/scenario-requirements.json` 的键是 tier 相对路径，例如 `prod/L1-struts2`、`test/L2-windows-ad`。修改 HCL 后必须重新生成它的 `hcl_sha256` 并复核镜像与 kernel/rootfs 依赖，否则 `scenario preflight` 会拒绝。

未入库的私有赛题在 `scripts/scenario-requirements.local.json` 补充，键同样使用相对路径；它只能新增条目，不能覆盖或放宽公开清单。

## 常用命令

```sh
./sysfield scenario templates                                  # 只列 prod/
./sysfield scenario import --all                               # 只导 prod/
./sysfield scenario import -s L1-struts2                        # 单个 prod 赛题
./sysfield scenario import --dir campaigns/scenarios/test/L2-windows-ad
SYSFIELD_PREFLIGHT_HOST=local ./sysfield scenario preflight --dir campaigns/scenarios/prod/L1-struts2
```

`--dir` 导入 `archive/` 下的目录会打印退役提示，仅供复现。

## 与比赛的关系

发布 revision 不创建环境。比赛 YAML 用目录名（不带 tier）引用赛题，CLI 与 E2E 按 `prod/` → `test/` 顺序解析；同名跨层会直接报错，避免把测试题误当正式题。

归档目录只改名不改内容，不删除已发布 revision、比赛、成绩或观测。旧比赛的 status/down/clean 仍使用原比赛 ID。
